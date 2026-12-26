package main

import (
	"bufio"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"
)

const portalHost = "192.168.4.1"

type credentials struct {
	SSID     string
	Password string
	Open     bool
	Cancel   bool
	// ServerOnly marks a request that only changes the OTA server, so the
	// station attempt is not started and the hotspot stays up.
	ServerOnly bool
	Server     string
	// WakeOnly marks a request that only changes the wake word.
	WakeOnly bool
	WakeWord string
	// PairPINOnly marks an explicit local pairing PIN request during a physical
	// provisioning session (Mute >= 5s). Strictly rejected on auto-fallback APs.
	PairPINOnly bool
}

// portalInit is handed to the portal process on stdin.
type portalInit struct {
	APs             []accessPoint `json:"aps"`
	Server          string        `json:"server"`
	WakeWord        string        `json:"wake_word"`
	PhysicalSession bool          `json:"physical_session,omitempty"`
	HotspotSSID     string        `json:"hotspot_ssid,omitempty"`
	DeviceID        string        `json:"device_id,omitempty"`
	ActivationCode  string        `json:"activation_code,omitempty"`
	PairPIN         string        `json:"pair_pin,omitempty"`
	TLSFingerprint  string        `json:"tls_fingerprint,omitempty"`
}

// portalReply is written back to the portal process once a server-only or
// wake-word change has been persisted. An empty Error means success; Server and
// WakeWord carry the value the manager read back from disk, so the portal can
// never report success for a setting that did not actually reach the flash.
type portalReply struct {
	Error    string `json:"error,omitempty"`
	Server   string `json:"server,omitempty"`
	WakeWord string `json:"wake_word,omitempty"`
	PairPIN  string `json:"pair_pin,omitempty"`
}

func (c credentials) valid() bool {
	if len(c.SSID) < 1 || len(c.SSID) > 32 || strings.ContainsRune(c.SSID, 0) {
		return false
	}
	if c.Open {
		return c.Password == ""
	}
	if len(c.Password) < 8 || len(c.Password) > 63 {
		return false
	}
	return strings.IndexFunc(c.Password, func(r rune) bool { return r < 32 || r > 126 }) < 0
}

type accessPoint struct {
	Name string
	DBM  string
	Mode string
}

// Display returns a label that is safe to draw in the portal. The real SSID is
// kept verbatim in the tappable entry so picking it still fills in the exact
// network name, but control, zero-width and bidirectional characters are
// stripped from what the user sees so they cannot reorder or break the layout.
func (a accessPoint) Display() string {
	return displaySSID(a.Name)
}

func displaySSID(name string) string {
	var out []rune
	space := false
	for _, r := range name {
		switch {
		case r == '\ufeff' || (r >= 0x200b && r <= 0x200f) || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069):
			continue
		case r < 32 || r == 127:
			space = true
		case r == ' ' || r == '\t':
			space = true
		default:
			if space && len(out) > 0 {
				out = append(out, ' ')
			}
			space = false
			out = append(out, r)
		}
	}
	if len(out) > maxDisplaySSID {
		out = append(out[:maxDisplaySSID], '…')
	}
	label := string(out)
	if strings.TrimSpace(label) == "" {
		return "(tanpa nama)"
	}
	return label
}

const maxDisplaySSID = 24

var page = template.Must(template.New("setup").Parse(`<!doctype html>
<html lang="id"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Wi-Fi Clova</title><style>body{font:1rem system-ui;margin:1.5rem auto;padding:0 1rem;max-width:32rem}
input,button{font:inherit;padding:.7rem;margin:.35rem 0;max-width:100%;box-sizing:border-box}
input:not([type=checkbox]){width:100%}button{cursor:pointer;display:block}h1{font-size:1.35rem}
h2{font-size:1.05rem;margin:1.6rem 0 .2rem}
#nets{list-style:none;padding:0;margin:.5rem 0}
#nets .net{display:flex;justify-content:space-between;align-items:center;gap:.5rem;width:100%;text-align:left;background:#f4f4f5;border:1px solid #d4d4d8;border-radius:.6rem}
#nets .net.sel{background:#e0e7ff;border-color:#6366f1}
#nets .net .label{overflow-wrap:anywhere}
#nets .net .meta{color:#52525b;font-size:.85rem;white-space:nowrap}
.hint{color:#52525b;font-size:.85rem;margin:.2rem 0}
.notice{background:#dcfce7;border:1px solid #86efac;border-radius:.6rem;padding:.7rem;overflow-wrap:anywhere}
.infobox{background:#f8fafc;border:1px solid #cbd5e1;border-radius:.6rem;padding:.75rem;margin:.75rem 0;font-size:.9rem}
.infobox code{background:#e2e8f0;padding:.1rem .35rem;border-radius:.3rem;font-weight:600}
.current{color:#52525b;font-size:.85rem;overflow-wrap:anywhere}
select{font:inherit;padding:.7rem;margin:.35rem 0;width:100%;box-sizing:border-box}
.save{background:#4f46e5;color:#fff;border:0;border-radius:.6rem;width:100%}
.save.alt{background:#3f3f46}</style>
<h1>Wi-Fi Clova</h1>
{{if or .HotspotSSID .DeviceID .ActivationCode .PairPIN .TLSFingerprint}}<div class="infobox">
{{if .HotspotSSID}}<div>Hotspot: <code>{{.HotspotSSID}}</code></div>{{end}}
{{if .DeviceID}}<div>Device ID: <code>{{.DeviceID}}</code></div>{{end}}
{{if .TLSFingerprint}}<div>TLS SHA-256: <code>{{.TLSFingerprint}}…</code></div>{{end}}
{{if .ActivationCode}}<div>Kode Aktivasi Xiaozhi: <code>{{.ActivationCode}}</code> (buka <b>xiaozhi.me</b>)</div>{{else if not .PhysicalSession}}<div class="hint">Mode pemulihan otomatis: tahan tombol <b>Mute 5 detik</b> pada speaker untuk menampilkan Kode Aktivasi / PIN.</div>{{end}}
{{if .PairPIN}}<div>PIN Pairing Android (sesi fisik aktif, berlaku 5 menit): <code>{{.PairPIN}}</code></div><div class="hint">Catat PIN ini, ketuk <b>Batal</b> (atau simpan Wi-Fi) agar Clova kembali ke jaringan rumah, lalu masukkan PIN di aplikasi Android (mode <b>PIN</b>).</div>{{else if .PhysicalSession}}<div class="hint">Pairing Android tanpa kabel: gunakan mode <b>Tombol O</b> (tahan tombol O 2 detik saat Clova di LAN), atau klik tombol di bawah untuk membuat PIN 6 digit offline.</div>{{else}}<div class="hint">Pairing Android: tahan tombol <b>O</b> 2 detik (LED biru) saat Clova di LAN, atau tahan <b>Mute 5 detik</b> untuk sesi fisik.</div>{{end}}
{{if .PhysicalSession}}<form action="/pair-pin" method="post" style="margin-top:.5rem"><input type="hidden" name="nonce" value="{{.Nonce}}"><button class="save alt">{{if .PairPIN}}Perbarui PIN Pairing Android (5 menit){{else}}Buat PIN Pairing Android (5 menit){{end}}</button></form>{{end}}
</div>{{end}}
{{if .Notice}}<p class="notice">{{.Notice}}</p>{{end}}
<form action="/save" method="post" autocomplete="off">
<input type="hidden" name="nonce" value="{{.Nonce}}">
<label for="ssid">Nama jaringan (SSID)</label>
<input id="ssid" name="ssid" list="nearby" maxlength="32" required>
<datalist id="nearby">{{range .APs}}<option value="{{.Name}}">{{.Display}} · {{.Mode}} · {{.DBM}} dBm</option>{{end}}</datalist>
{{if .APs}}<p>Ketuk salah satu jaringan untuk mengisi kolom di atas:</p><ul id="nets">{{range .APs}}<li><button type="button" class="net" data-ssid="{{.Name}}" data-open="{{if eq .Mode "Terbuka"}}1{{else}}0{{end}}"><span class="label">{{.Display}}</span><span class="meta">{{.Mode}} · {{.DBM}} dBm</span></button></li>{{end}}</ul>{{end}}
<label for="password">Sandi Wi-Fi</label>
<input id="password" name="password" type="password" maxlength="63" autocomplete="new-password">
<label><input type="checkbox" id="open" name="open" value="yes"> Jaringan terbuka (tanpa sandi)</label>
<p>Clova akan menutup hotspot sementara untuk menguji jaringan. Jika gagal, sambungkan kembali ke hotspot yang sama.</p>
<button class="save">Simpan dan sambungkan</button></form>
<h2>Server OTA (opsional)</h2>
<form action="/save-server" method="post" autocomplete="off">
<input type="hidden" name="nonce" value="{{.Nonce}}">
<label for="server">Alamat server OTA</label>
<input id="server" name="server" maxlength="200" inputmode="url" autocapitalize="off" spellcheck="false" placeholder="https://api.tenclass.net/xiaozhi/ota/" value="{{.Server}}">
<p class="hint">Kosongkan untuk memakai server bawaan Xiaozhi.me. Isi hanya jika Anda memakai server Xiaozhi sendiri.</p>
<p class="current">Server saat ini: {{if .Server}}{{.Server}}{{else}}bawaan Xiaozhi.me{{end}}</p>
<button class="save alt">Simpan server</button></form>
<h2>Kata pemicu (wake word)</h2>
<form action="/save-wakeword" method="post" autocomplete="off">
<input type="hidden" name="nonce" value="{{.Nonce}}">
<label for="wakeword">Panggil Clova dengan</label>
<select id="wakeword" name="wakeword">{{range .WakeOptions}}<option value="{{.Name}}"{{if .Selected}} selected{{end}}>{{.Label}}</option>{{end}}</select>
<p class="hint">Hanya satu model yang aktif, jadi CPU dan RAM tetap hemat. "Jarvis" berarti ucapkan "Hey Jarvis". Pilihan berlaku setelah Clova tersambung kembali.</p>
<button class="save alt">Simpan kata pemicu</button></form>
<form action="/cancel" method="post"><input type="hidden" name="nonce" value="{{.Nonce}}"><button>Batal</button></form>
<script nonce="{{.ScriptNonce}}">(function(){
var ssid=document.getElementById('ssid'),pw=document.getElementById('password'),open=document.getElementById('open');
var nets=document.querySelectorAll('#nets .net');
Array.prototype.forEach.call(nets,function(b){
b.addEventListener('click',function(){
ssid.value=b.getAttribute('data-ssid');
open.checked=b.getAttribute('data-open')==='1';
Array.prototype.forEach.call(nets,function(x){x.classList.remove('sel');});
b.classList.add('sel');
if(!open.checked){pw.focus();}
});
});
})();</script></html>`))

var notice = template.Must(template.New("notice").Parse(`<!doctype html>
<html lang="id"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Wi-Fi Clova</title><body style="font:1rem system-ui;margin:2rem auto;padding:0 1rem;max-width:32rem"><p>{{.}}</p></body></html>`))

type portal struct {
	mu              sync.Mutex
	owner           string
	nonce           string
	sent            bool
	aps             []accessPoint
	server          string
	wake            string
	physicalSession bool
	hotspotSSID     string
	deviceID        string
	activationCode  string
	pairPIN         string
	tlsFingerprint  string
	reply           *bufio.Reader
	submit          func(credentials) error
}

func isPortalAPClientIP(ip string) bool {
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return false
	}
	v4 := parsed.To4()
	return v4 != nil && v4[0] == 192 && v4[1] == 168 && v4[2] == 4 && v4[3] != 0 && v4[3] != 255
}

func (p *portal) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Host != portalHost && r.Host != portalHost+":80" {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			http.Redirect(w, r, "http://"+portalHost+"/", http.StatusFound)
		} else {
			http.Error(w, "Alamat portal salah.", http.StatusForbidden)
		}
		return
	}
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !isPortalAPClientIP(ip) {
		http.Error(w, "Akses portal hanya diizinkan melalui hotspot provisioning lokal.", http.StatusForbidden)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if r.Method == http.MethodGet && r.URL.Path == "/" {
		// The AP admits one station at a time, so the first client keeps the page.
		if p.owner != "" && p.owner != ip {
			http.Error(w, "Portal sedang digunakan oleh HP lain.", http.StatusLocked)
			return
		}
		p.owner = ip
		p.render(w, "")
		return
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	if r.Method != http.MethodPost || (r.URL.Path != "/save" && r.URL.Path != "/cancel" && r.URL.Path != "/save-server" && r.URL.Path != "/save-wakeword" && r.URL.Path != "/pair-pin") {
		http.Error(w, "Permintaan tidak didukung.", http.StatusMethodNotAllowed)
		return
	}
	if p.owner != "" && p.owner != ip {
		http.Error(w, "Portal sedang digunakan oleh HP lain.", http.StatusLocked)
		return
	}
	// Android's captive portal WebView posts without a usable Origin and marks
	// the request as cross-site, so only an explicitly foreign origin is
	// rejected here. The single-use nonce below is the real protection.
	if origin := requestOrigin(r); origin != "" && !samePortalHost(origin) {
		http.Error(w, "Sesi portal tidak valid.", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := r.ParseForm(); err != nil || subtle.ConstantTimeCompare([]byte(r.PostForm.Get("nonce")), []byte(p.nonce)) != 1 {
		http.Error(w, "Sesi portal tidak valid.", http.StatusForbidden)
		return
	}
	if r.URL.Path == "/pair-pin" {
		p.requestPairPIN(w)
		return
	}
	if r.URL.Path == "/save-server" {
		p.saveServer(w, r.PostForm.Get("server"))
		return
	}
	if r.URL.Path == "/save-wakeword" {
		p.saveWakeWord(w, r.PostForm.Get("wakeword"))
		return
	}
	if p.sent {
		http.Error(w, "Permintaan sedang diproses.", http.StatusConflict)
		return
	}
	request := credentials{
		SSID: r.PostForm.Get("ssid"), Password: r.PostForm.Get("password"),
		Open: r.PostForm.Get("open") == "yes", Cancel: r.URL.Path == "/cancel",
	}
	if !request.Cancel && !request.valid() {
		http.Error(w, "Periksa nama jaringan dan sandi, lalu coba lagi.", http.StatusBadRequest)
		return
	}
	message := "Clova sedang menguji jaringan. Sambungkan kembali ke hotspot ini jika gagal."
	if request.Cancel {
		message = "Pengaturan dibatalkan. Clova akan mencoba jaringan tersimpan."
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = notice.Execute(w, message)
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	p.sent = true
	_ = p.submit(request)
}

// saveServer stores a new OTA endpoint without touching the Wi-Fi settings, so
// the hotspot stays up and the phone keeps its page. The URL is checked here
// only syntactically: while the hotspot is up the device has no internet and
// cannot probe the endpoint yet.
func (p *portal) saveServer(w http.ResponseWriter, raw string) {
	requested, err := normalizeServerURL(raw)
	if err != nil {
		http.Error(w, "Server OTA tidak dapat dipakai: "+err.Error()+".", http.StatusBadRequest)
		return
	}
	if requested == p.server {
		p.render(w, "Server OTA tidak berubah.")
		return
	}
	if err := p.submit(credentials{ServerOnly: true, Server: requested}); err != nil {
		http.Error(w, "Portal tidak siap.", http.StatusInternalServerError)
		return
	}
	reply, ok := p.awaitReply()
	if !ok {
		http.Error(w, "Server OTA tidak dapat dikonfirmasi.", http.StatusInternalServerError)
		return
	}
	if reply.Error != "" {
		http.Error(w, "Server OTA gagal disimpan: "+reply.Error+".", http.StatusInternalServerError)
		return
	}
	// The manager reports what it read back from the file, so a save that never
	// reached the flash is reported as a failure instead of a green notice.
	if reply.Server != requested {
		http.Error(w, "Server OTA tidak tersimpan di perangkat.", http.StatusInternalServerError)
		return
	}
	p.server = requested
	if requested == "" {
		p.render(w, "Server OTA dikembalikan ke server bawaan Xiaozhi.me.")
		return
	}
	p.render(w, "Server OTA disimpan: "+requested)
}

// saveWakeWord stores the chosen wake word, keeping the hotspot up so the phone
// keeps its page. Only one model is ever active, so CPU and RAM stay flat.
func (p *portal) saveWakeWord(w http.ResponseWriter, raw string) {
	requested, err := normalizeWakeWord(raw)
	if err != nil {
		http.Error(w, "Kata pemicu tidak dapat dipakai.", http.StatusBadRequest)
		return
	}
	if effectiveWakeWord(requested) == effectiveWakeWord(p.wake) {
		p.render(w, "Kata pemicu tidak berubah: Clova mendengarkan \""+
			wakeWordPhrase(effectiveWakeWord(p.wake))+"\".")
		return
	}
	if err := p.submit(credentials{WakeOnly: true, WakeWord: requested}); err != nil {
		http.Error(w, "Portal tidak siap.", http.StatusInternalServerError)
		return
	}
	reply, ok := p.awaitReply()
	if !ok {
		http.Error(w, "Kata pemicu tidak dapat dikonfirmasi.", http.StatusInternalServerError)
		return
	}
	if reply.Error != "" {
		http.Error(w, "Kata pemicu gagal disimpan: "+reply.Error+".", http.StatusInternalServerError)
		return
	}
	// The manager reports the model it read back from the file, so the portal
	// never claims a model is active when the setting did not reach the flash.
	// Compared as models, not as raw strings: the default is stored by removing
	// the file, so a stored "" and a requested "alexa" are the same choice.
	if effectiveWakeWord(reply.WakeWord) != effectiveWakeWord(requested) {
		http.Error(w, "Kata pemicu tidak tersimpan di perangkat.", http.StatusInternalServerError)
		return
	}
	p.wake = requested
	p.render(w, "Kata pemicu disimpan: panggil Clova dengan \""+wakeWordPhrase(requested)+"\".")
}

// requestPairPIN asks the privileged supervisor to issue a fresh 6-digit
// volatile pairing PIN (5 min TTL) strictly during a physical provisioning
// session (Mute >= 5s). Auto-fallback AP sessions are always rejected (403).
func (p *portal) requestPairPIN(w http.ResponseWriter) {
	if !p.physicalSession {
		http.Error(w, "PIN pairing hanya tersedia pada sesi provisioning fisik (tahan tombol Mute 5 detik).", http.StatusForbidden)
		return
	}
	if err := p.submit(credentials{PairPINOnly: true}); err != nil {
		http.Error(w, "Portal tidak siap.", http.StatusInternalServerError)
		return
	}
	reply, ok := p.awaitReply()
	if !ok {
		http.Error(w, "PIN pairing tidak dapat dikonfirmasi.", http.StatusInternalServerError)
		return
	}
	if reply.Error != "" || len(reply.PairPIN) != 6 {
		http.Error(w, "PIN pairing gagal dibuat.", http.StatusInternalServerError)
		return
	}
	p.pairPIN = reply.PairPIN
	p.render(w, "PIN Pairing Android siap ("+reply.PairPIN+", berlaku 5 menit). Catat PIN ini, ketuk Batal atau Simpan Wi-Fi agar Clova kembali ke jaringan rumah, lalu masukkan PIN di aplikasi Android.")
}

// awaitReply blocks until the manager has persisted a server-only or wake-word
// change. The boolean reports whether the manager answered at all.
func (p *portal) awaitReply() (portalReply, bool) {
	if p.reply == nil {
		return portalReply{}, false
	}
	line, err := p.reply.ReadString('\n')
	if err != nil && line == "" {
		return portalReply{}, false
	}
	var reply portalReply
	if json.Unmarshal([]byte(line), &reply) != nil {
		return portalReply{}, false
	}
	return reply, true
}

func (p *portal) render(w http.ResponseWriter, message string) {
	scriptNonce, err := newNonce()
	if err != nil {
		http.Error(w, "Portal tidak siap.", http.StatusInternalServerError)
		return
	}
	type option struct {
		Name     string
		Label    string
		Selected bool
	}
	current := effectiveWakeWord(p.wake)
	options := make([]option, 0, len(wakeWordModels))
	for _, model := range wakeWordModels {
		options = append(options, option{Name: model.Name, Label: model.Label, Selected: model.Name == current})
	}
	actCode, pairPIN := "", ""
	if p.physicalSession {
		actCode = p.activationCode
		pairPIN = p.pairPIN
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'nonce-"+scriptNonce+"'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = page.Execute(w, struct {
		Nonce           string
		ScriptNonce     string
		APs             []accessPoint
		Server          string
		WakeOptions     []option
		Notice          string
		PhysicalSession bool
		HotspotSSID     string
		DeviceID        string
		ActivationCode  string
		PairPIN         string
		TLSFingerprint  string
	}{p.nonce, scriptNonce, p.aps, p.server, options, message, p.physicalSession, p.hotspotSSID, p.deviceID, actCode, pairPIN, p.tlsFingerprint})
}

func newNonce() (string, error) {
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(secret[:]), nil
}

// requestOrigin returns the posting origin, or "" when the browser did not send
// one. Android reports "null" for the captive portal WebView.
func requestOrigin(r *http.Request) string {
	if origin := r.Header.Get("Origin"); origin != "" && origin != "null" {
		return origin
	}
	if ref := r.Header.Get("Referer"); ref != "" {
		if parsed, err := url.Parse(ref); err == nil && parsed.Host != "" {
			return parsed.Scheme + "://" + parsed.Host
		}
	}
	return ""
}

func samePortalHost(origin string) bool {
	parsed, err := url.Parse(origin)
	return err == nil && parsed.Hostname() == portalHost
}

// The supervisor passes a prebound socket. This process runs as nobody.
func servePortal() error {
	if os.Geteuid() == 0 {
		// Vendor NAND has a root-only / directory. Drop privileges after exec
		// but before reading the configuration pipe or using the listener.
		if err := syscall.Setgroups(nil); err != nil {
			return err
		}
		if err := syscall.Setgid(65534); err != nil {
			return err
		}
		if err := syscall.Setuid(65534); err != nil {
			return err
		}
	}
	var init portalInit
	if err := json.NewDecoder(io.LimitReader(os.Stdin, 65536)).Decode(&init); err != nil {
		return errors.New("portal initialization failed")
	}
	nonce, err := newNonce()
	if err != nil {
		return err
	}
	// fd 4 carries the manager's acknowledgement of a server-only change. It is
	// optional so the portal can still be started by hand for debugging.
	var reply *bufio.Reader
	if descriptor := os.NewFile(4, "portal reply"); descriptor != nil {
		reply = bufio.NewReader(descriptor)
	}
	socket := os.NewFile(3, "portal listener")
	ln, err := net.FileListener(socket)
	_ = socket.Close()
	if err != nil {
		return err
	}
	defer ln.Close()
	server := http.Server{
		Handler: &portal{
			nonce: nonce, aps: init.APs, server: init.Server, wake: init.WakeWord,
			physicalSession: init.PhysicalSession,
			hotspotSSID: init.HotspotSSID, deviceID: init.DeviceID,
			activationCode: init.ActivationCode, pairPIN: init.PairPIN, tlsFingerprint: init.TLSFingerprint,
			reply: reply, submit: func(c credentials) error { return json.NewEncoder(os.Stdout).Encode(c) },
		},
		ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 7 * time.Second, WriteTimeout: 7 * time.Second,
		IdleTimeout: 15 * time.Second, MaxHeaderBytes: 4096,
		ErrorLog: log.New(io.Discard, "", 0),
	}
	if _, err := io.WriteString(os.Stdout, "R"); err != nil {
		return err
	}
	return server.Serve(ln)
}
