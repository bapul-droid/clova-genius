package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	nativeReadTimeout = 20 * time.Second
	defaultLabFFmpeg  = "/tmp/clova-mini-media-lab/ffmpeg-pipe-aarch64-static"
	prodFFmpegPath    = "/usr/local/bin/clova-media-dec"
)

func resolveNativeDecoderBin() string {
	for _, p := range []string{
		strings.TrimSpace(os.Getenv("CLOVA_MEDIA_DEC")),
		defaultLabFFmpeg,
		prodFFmpegPath,
	} {
		if p == "" {
			continue
		}
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

func newNativeHTTPClient() *http.Client {
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 15 * time.Second,
	}
	tr := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		MaxIdleConns:          4,
		IdleConnTimeout:       30 * time.Second,
	}
	return &http.Client{
		Transport: tr,
		Timeout:   0, // streaming body bounded by readTimeoutReader + ctx
	}
}

func validateNativeStreamURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("skema URL tidak didukung: %q (hanya http/https)", u.Scheme)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("host URL kosong")
	}
	return u, nil
}

// readTimeoutReader cancels the request context if no bytes arrive within timeout,
// preventing hangs on half-open TCP connections.
type readTimeoutReader struct {
	r       io.Reader
	timeout time.Duration
	timer   *time.Timer
	mu      sync.Mutex
	closed  bool
}

func newReadTimeoutReader(r io.Reader, timeout time.Duration, cancel context.CancelFunc) *readTimeoutReader {
	rt := &readTimeoutReader{r: r, timeout: timeout}
	if timeout > 0 && cancel != nil {
		rt.timer = time.AfterFunc(timeout, func() {
			rt.mu.Lock()
			c := rt.closed
			rt.mu.Unlock()
			if !c {
				cancel()
			}
		})
		rt.timer.Stop() // Armed only while Read() is actively waiting on network I/O
	}
	return rt
}

func (rt *readTimeoutReader) Read(p []byte) (int, error) {
	rt.mu.Lock()
	if !rt.closed && rt.timer != nil {
		rt.timer.Reset(rt.timeout)
	}
	rt.mu.Unlock()
	n, err := rt.r.Read(p)
	rt.mu.Lock()
	if rt.timer != nil {
		rt.timer.Stop()
	}
	rt.mu.Unlock()
	return n, err
}

func (rt *readTimeoutReader) Stop() {
	rt.mu.Lock()
	rt.closed = true
	if rt.timer != nil {
		rt.timer.Stop()
	}
	rt.mu.Unlock()
}

type icyDemuxReader struct {
	r         io.Reader
	metaInt   int
	remaining int
	onTitle   func(string)
	lastTitle string
	metaCount atomic.Int64
}

func newICYDemuxReader(r io.Reader, metaInt int, onTitle func(string)) *icyDemuxReader {
	return &icyDemuxReader{r: r, metaInt: metaInt, remaining: metaInt, onTitle: onTitle}
}

func parseICYStreamTitle(block []byte) string {
	s := strings.TrimRight(string(block), "\x00")
	const key = "StreamTitle='"
	idx := strings.Index(s, key)
	if idx < 0 {
		return ""
	}
	rest := s[idx+len(key):]
	if end := strings.Index(rest, "';"); end >= 0 {
		return strings.TrimSpace(rest[:end])
	}
	if end := strings.IndexByte(rest, '\''); end >= 0 {
		return strings.TrimSpace(rest[:end])
	}
	return strings.TrimSpace(rest)
}

func (d *icyDemuxReader) Read(p []byte) (int, error) {
	if d.metaInt <= 0 {
		return d.r.Read(p)
	}
	if d.remaining == 0 {
		var lenBuf [1]byte
		if _, err := io.ReadFull(d.r, lenBuf[:]); err != nil {
			return 0, err
		}
		metaLen := int(lenBuf[0]) * 16
		if metaLen > 0 {
			meta := make([]byte, metaLen)
			if _, err := io.ReadFull(d.r, meta); err != nil {
				return 0, err
			}
			d.metaCount.Add(1)
			if title := parseICYStreamTitle(meta); title != "" && title != d.lastTitle {
				d.lastTitle = title
				if d.onTitle != nil {
					d.onTitle(title)
				}
			}
		}
		d.remaining = d.metaInt
	}
	limit := len(p)
	if limit > d.remaining {
		limit = d.remaining
	}
	n, err := d.r.Read(p[:limit])
	d.remaining -= n
	return n, err
}

type m3u8Playlist struct {
	isMaster       bool
	variantURL     string
	initURL        string
	segments       []string
	mediaSequence  int64
	targetDuration time.Duration
	endList        bool
}

func resolveRefURL(base *url.URL, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ""
	}
	u, err := url.Parse(ref)
	if err != nil {
		return ref
	}
	if base == nil {
		return u.String()
	}
	return base.ResolveReference(u).String()
}

func parseM3U8Playlist(baseURL *url.URL, body string) (m3u8Playlist, error) {
	var pl m3u8Playlist
	sc := bufio.NewScanner(strings.NewReader(body))
	sc.Buffer(make([]byte, 0, 16*1024), 512*1024)
	sawHeader := false
	expectVariant := false
	bestBW := int64(-1)
	var curBW int64
	expectSeg := false

	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if line == "#EXTM3U" {
			sawHeader = true
			continue
		}
		if strings.HasPrefix(line, "#EXT-X-STREAM-INF:") {
			pl.isMaster = true
			expectVariant = true
			curBW = 0
			for _, tok := range strings.Split(strings.TrimPrefix(line, "#EXT-X-STREAM-INF:"), ",") {
				if strings.HasPrefix(tok, "BANDWIDTH=") {
					v, _ := strconv.ParseInt(strings.TrimPrefix(tok, "BANDWIDTH="), 10, 64)
					curBW = v
				}
			}
			continue
		}
		if strings.HasPrefix(line, "#EXT-X-MEDIA-SEQUENCE:") {
			v, _ := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(line, "#EXT-X-MEDIA-SEQUENCE:")), 10, 64)
			pl.mediaSequence = v
			continue
		}
		if strings.HasPrefix(line, "#EXT-X-TARGETDURATION:") {
			v, _ := strconv.ParseFloat(strings.TrimSpace(strings.TrimPrefix(line, "#EXT-X-TARGETDURATION:")), 64)
			if v > 0 {
				pl.targetDuration = time.Duration(v * float64(time.Second))
			}
			continue
		}
		if strings.HasPrefix(line, "#EXT-X-MAP:") {
			const k = `URI="`
			if idx := strings.Index(line, k); idx >= 0 {
				rest := line[idx+len(k):]
				if end := strings.IndexByte(rest, '"'); end >= 0 {
					pl.initURL = resolveRefURL(baseURL, rest[:end])
				}
			}
			continue
		}
		if strings.HasPrefix(line, "#EXTINF:") {
			expectSeg = true
			continue
		}
		if line == "#EXT-X-ENDLIST" {
			pl.endList = true
			continue
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		if expectVariant {
			expectVariant = false
			if bestBW < 0 || (curBW > 0 && (bestBW == 0 || curBW < bestBW)) {
				bestBW = curBW
				pl.variantURL = resolveRefURL(baseURL, line)
			}
			continue
		}
		if expectSeg || !pl.isMaster {
			expectSeg = false
			pl.segments = append(pl.segments, resolveRefURL(baseURL, line))
		}
	}
	if !sawHeader {
		return pl, fmt.Errorf("bukan playlist M3U8 valid (tidak ada #EXTM3U)")
	}
	if pl.isMaster && pl.variantURL == "" {
		return pl, fmt.Errorf("master playlist M3U8 tidak berisi varian")
	}
	return pl, sc.Err()
}

func looksLikeM3U8(u *url.URL, contentType string) bool {
	ct := strings.ToLower(contentType)
	if strings.Contains(ct, "mpegurl") || strings.Contains(ct, "vnd.apple.mpegurl") {
		return true
	}
	return u != nil && strings.HasSuffix(strings.ToLower(u.Path), ".m3u8")
}

func looksLikeOggStream(u *url.URL, contentType string) bool {
	ct := strings.ToLower(contentType)
	if strings.Contains(ct, "ogg") || strings.Contains(ct, "opus") {
		return true
	}
	return u != nil && (strings.HasSuffix(strings.ToLower(u.Path), ".ogg") || strings.HasSuffix(strings.ToLower(u.Path), ".opus"))
}

type boundedLogBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (b *boundedLogBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.buf.Len()+len(p) > b.max {
		rem := b.max - b.buf.Len()
		if rem > 0 {
			b.buf.Write(p[:rem])
		}
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (b *boundedLogBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(b.buf.String())
}

func (mp *MediaPlayer) runFFmpegPipe(ctx context.Context, decBin string, onFirstAudio func(), feedFn func(w io.Writer) error) error {
	cmd := exec.CommandContext(ctx, decBin,
		"-hide_banner", "-loglevel", "error",
		"-threads", "1",
		"-i", "pipe:0",
		"-vn", "-sn", "-dn",
		"-ar", "48000", "-ac", "2",
		"-f", "s16le", "pipe:1",
	)
	inPipe, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	outPipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderrBuf := &boundedLogBuf{max: 1024}
	cmd.Stderr = stderrBuf
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("gagal start ffmpeg-pipe: %w", err)
	}
	mp.decPID.Store(int32(cmd.Process.Pid))
	defer mp.decPID.Store(0)

	decDone := make(chan struct{})
	go func() {
		defer close(decDone)
		buf := make([]byte, 7680) // 40ms chunks @ 48kHz stereo S16_LE
		first := true
		for {
			n, rerr := outPipe.Read(buf)
			if n > 0 {
				mp.pcmBytes.Add(int64(n))
				if first {
					first = false
					if mp.firstAudioMs.Load() < 0 {
						if st := mp.startAtNs.Load(); st > 0 {
							mp.firstAudioMs.Store((time.Now().UnixNano() - st) / 1e6)
						}
					}
					if onFirstAudio != nil {
						onFirstAudio()
					}
				}
				if werr := mp.mixer.mediaQ.Write(ctx, buf[:n]); werr != nil {
					break
				}
			}
			if rerr != nil {
				break
			}
		}
	}()

	feedErr := feedFn(inPipe)
	_ = inPipe.Close()
	<-decDone
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if feedErr != nil {
		return feedErr
	}
	if waitErr != nil {
		if msg := stderrBuf.String(); msg != "" {
			return fmt.Errorf("ffmpeg-pipe gagal: %w (%s)", waitErr, msg)
		}
		return fmt.Errorf("ffmpeg-pipe gagal: %w", waitErr)
	}
	return nil
}

func (mp *MediaPlayer) fetchPlaylistText(ctx context.Context, client *http.Client, rawURL string) (*url.URL, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("HTTP %d pada playlist", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	return resp.Request.URL, string(b), err
}

func (mp *MediaPlayer) fetchHLSSegment(ctx context.Context, client *http.Client, segURL string, timeout time.Duration, w io.Writer) error {
	sCtx, sCancel := context.WithCancel(ctx)
	defer sCancel()
	req, err := http.NewRequestWithContext(sCtx, http.MethodGet, segURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("segmen HTTP %d", resp.StatusCode)
	}
	rt := newReadTimeoutReader(resp.Body, timeout, sCancel)
	defer rt.Stop()
	n, err := io.Copy(w, rt)
	mp.netBytes.Add(n)
	return err
}

func (mp *MediaPlayer) playHLSStream(ctx context.Context, client *http.Client, baseURL *url.URL, initialBody, decBin string, isLive bool, onFirstAudio func()) error {
	pl, err := parseM3U8Playlist(baseURL, initialBody)
	if err != nil {
		return err
	}
	curURL := baseURL.String()
	for hops := 0; pl.isMaster && hops < 3; hops++ {
		fmt.Printf("[MEDIA][HLS] Master -> varian %s\n", pl.variantURL)
		nextBase, nextBody, ferr := mp.fetchPlaylistText(ctx, client, pl.variantURL)
		if ferr != nil {
			return ferr
		}
		curURL = nextBase.String()
		baseURL = nextBase
		pl, err = parseM3U8Playlist(baseURL, nextBody)
		if err != nil {
			return err
		}
	}
	if pl.isMaster {
		return fmt.Errorf("terlalu banyak redirect master playlist M3U8")
	}
	fmt.Printf("[MEDIA][HLS] Media playlist: seg=%d seq=%d endList=%v\n", len(pl.segments), pl.mediaSequence, pl.endList)
	seenSeq := make(map[string]bool)
	sentInit := false
	timeout := mp.readTimeout
	if timeout <= 0 {
		timeout = nativeReadTimeout
	}
	return mp.runFFmpegPipe(ctx, decBin, onFirstAudio, func(w io.Writer) error {
		for {
			if pl.initURL != "" && !sentInit {
				if err := mp.fetchHLSSegment(ctx, client, pl.initURL, timeout, w); err != nil {
					return err
				}
				sentInit = true
			}
			added := 0
			for idx, seg := range pl.segments {
				key := fmt.Sprintf("%d:%s", pl.mediaSequence+int64(idx), seg)
				if seenSeq[key] {
					continue
				}
				seenSeq[key] = true
				added++
				if err := mp.fetchHLSSegment(ctx, client, seg, timeout, w); err != nil {
					return err
				}
			}
			// Bound seenSeq memory during multi-hour live radio runs.
			if len(seenSeq) > 256 {
				seenSeq = make(map[string]bool)
				for idx, seg := range pl.segments {
					seenSeq[fmt.Sprintf("%d:%s", pl.mediaSequence+int64(idx), seg)] = true
				}
			}
			if pl.endList || !isLive {
				return nil
			}
			wait := pl.targetDuration / 2
			if wait < 1*time.Second || wait > 6*time.Second {
				wait = 2 * time.Second
			}
			if added == 0 {
				wait = 1 * time.Second
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(wait):
			}
			nextBase, nextBody, ferr := mp.fetchPlaylistText(ctx, client, curURL)
			if ferr != nil {
				return ferr
			}
			pl, err = parseM3U8Playlist(nextBase, nextBody)
			if err != nil {
				return err
			}
		}
	})
}

func (mp *MediaPlayer) playStreamOnce(ctx context.Context, rawURL, forceEngine string, isLive bool, onFirstAudio func()) error {
	parsed, err := validateNativeStreamURL(rawURL)
	if err != nil {
		return err
	}
	reqCtx, reqCancel := context.WithCancel(ctx)
	defer reqCancel()

	client := mp.httpClient
	if client == nil {
		client = newNativeHTTPClient()
	}
	timeout := mp.readTimeout
	if timeout <= 0 {
		timeout = nativeReadTimeout
	}

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Icy-MetaData", "1")

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	ct := resp.Header.Get("Content-Type")
	decBin := resolveNativeDecoderBin()
	useOpus := forceEngine == "opus" || (forceEngine != "ffmpeg" && (looksLikeOggStream(resp.Request.URL, ct) || decBin == ""))

	if useOpus {
		mp.setEngine("opus")
		return mp.playOggFromResponse(reqCtx, reqCancel, resp, timeout, onFirstAudio)
	}

	mp.setEngine("ffmpeg")
	if looksLikeM3U8(resp.Request.URL, ct) {
		bodyBytes, rerr := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
		if rerr != nil {
			return rerr
		}
		return mp.playHLSStream(reqCtx, client, resp.Request.URL, string(bodyBytes), decBin, isLive, onFirstAudio)
	}

	metaInt := 0
	if rawMeta := strings.TrimSpace(resp.Header.Get("Icy-MetaInt")); rawMeta != "" {
		_, _ = fmt.Sscanf(rawMeta, "%d", &metaInt)
	}
	if icyName := strings.TrimSpace(resp.Header.Get("Icy-Name")); icyName != "" {
		fmt.Printf("[MEDIA][ICY] Station: %s (metaint=%d, ct=%s)\n", icyName, metaInt, ct)
	}

	rt := newReadTimeoutReader(resp.Body, timeout, reqCancel)
	defer rt.Stop()
	var audioSrc io.Reader = rt
	if metaInt > 0 {
		audioSrc = newICYDemuxReader(rt, metaInt, func(title string) {
			mp.setICYTitle(title)
			fmt.Printf("[MEDIA][ICY] StreamTitle: %s\n", title)
		})
	}

	return mp.runFFmpegPipe(reqCtx, decBin, onFirstAudio, func(w io.Writer) error {
		buf := make([]byte, 16*1024)
		for {
			n, rerr := audioSrc.Read(buf)
			if n > 0 {
				mp.netBytes.Add(int64(n))
				if _, werr := w.Write(buf[:n]); werr != nil {
					return werr
				}
			}
			if rerr == io.EOF {
				return nil
			}
			if rerr != nil {
				return rerr
			}
		}
	})
}
