package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (a *ClovaApp) initV150Services(cfg *ClovaConfig, ctx context.Context) {
	a.weather = NewWeatherService(cfg)
	a.prayer = NewPrayerService("", a.weather.GetLocation())
	a.quran = NewQuranService("")
	a.scheduler = NewLocalScheduler("")

	a.weather.SetOnLocationChange(func(loc WeatherLocation) {
		if a.prayer != nil {
			a.prayer.SyncLocation(loc)
		}
	})
	a.scheduler.SetTimezoneFunc(a.prayer.LocationTZ)
	a.scheduler.SetPrayerProvider(a.prayer.DueEventsForScheduler)
	a.scheduler.SetOnFire(a.handleSchedulerFire)
	a.scheduler.Start(ctx)
}

// handleSchedulerFire plays alarm/timer/reminder/azan audio through the existing
// AudioPlayer/AudioMixer, safely coordinating with active radio/YouTube/Quran or Bluetooth,
// applying independent transient volume, and restoring original volume + media state cleanly.
func (a *ClovaApp) handleSchedulerFire(ctx context.Context, ev RingingEvent) {
	fmt.Printf("[SCHED] FIRE kind=%s id=%s label=%q msg=%q\n", ev.Kind, ev.ID, ev.Label, ev.Message)
	setLED("yellow")

	wasMediaPlaying := false
	if a.media != nil && a.media.IsActive() {
		st := a.media.Status()
		if st.State == "playing" {
			wasMediaPlaying = true
			a.media.Pause()
		}
	}

	// Registered FIRST so it runs LAST (LIFO), AFTER original volume is restored.
	defer func() {
		if wasMediaPlaying && a.media != nil {
			_ = a.media.Resume(false)
			setLED("blue")
		} else if a.State() == StateStandby {
			setLED("green")
		}
	}()

	if a.player == nil {
		return
	}

	targetVol := defaultAlarmVolume
	if ev.Kind == KindAzan {
		targetVol = defaultAzanVolume
		if a.prayer != nil {
			targetVol = a.prayer.GetConfig().AzanVolume
		}
	} else if a.scheduler != nil {
		targetVol = a.scheduler.GetAlarmVolume()
	}
	// Registered SECOND so it restores original volume BEFORE media resumes.
	restoreVol := a.player.SetTransientVolume(targetVol)
	defer restoreVol()

	// Real offline compressed Azan audio (azan_regular.ogg for all 5 prayers) via existing clova-media-dec
	if ev.Kind == KindAzan {
		custom := ""
		if a.prayer != nil {
			custom = strings.TrimSpace(a.prayer.GetConfig().CustomAudio)
		}
		if azanPath := resolveLocalAzanAudioPath(custom); azanPath != "" {
			fmt.Printf("[AZAN] Memutar audio azan lokal offline (vol=%d%%): %s\n", targetVol, azanPath)
			if err := a.player.playLocalCompressedAudio48k(ctx, azanPath); err == nil || ctx.Err() != nil {
				return
			} else {
				fmt.Printf("[AZAN] Fallback ke nada azan internal karena decode gagal: %v\n", err)
			}
		}
	}

	chime := synthesizeAlarmChime48k(ev.Kind)
	loops := 4
	if ev.Kind == KindAzan || ev.Kind == KindReminder {
		loops = 2
	}
	for i := 0; i < loops; i++ {
		if ctx.Err() != nil {
			return
		}
		_ = a.player.playRaw48kStereo(ctx, chime)
		if i < loops-1 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(750 * time.Millisecond):
			}
		}
	}
}

// ---------- Al-Qur'an Playback via Existing Media Engine ----------

func (a *ClovaApp) playQuranSurah(surahQuery, qariID string) (SurahInfo, QariInfo, string, error) {
	if a.quran == nil {
		return SurahInfo{}, QariInfo{}, "", fmt.Errorf("layanan Al-Qur'an belum siap")
	}
	var su SurahInfo
	var ok bool
	if strings.TrimSpace(surahQuery) == "" {
		su = quranSurahs[0]
		ok = true
	} else {
		su, ok = FindSurah(surahQuery)
	}
	if !ok {
		return SurahInfo{}, QariInfo{}, "", fmt.Errorf("surah '%s' tidak ditemukan", surahQuery)
	}
	su, qi, streamURL, err := a.quran.StreamURL(su.Number, qariID)
	if err != nil {
		return SurahInfo{}, QariInfo{}, "", err
	}
	if a.btActive.Load() {
		a.setBluetoothModeWithFeedback(false, false)
	}
	title := fmt.Sprintf("QS %d. %s — %s", su.Number, su.Name, qi.Name)
	if a.media != nil {
		a.media.PlayURL(streamURL, title, "quran", false)
	}
	a.quran.MarkPlaying(su.Number, qi.ID)
	a.mediaStartedInSess.Store(1)
	if a.State() == StateStandby && a.player != nil {
		a.setState(StateMediaPlaying)
	}
	return su, qi, streamURL, nil
}

func (a *ClovaApp) playQuranRadio(stationQuery string) (QuranRadioStation, error) {
	if a.quran == nil {
		return QuranRadioStation{}, fmt.Errorf("layanan Al-Qur'an belum siap")
	}
	st, ok := FindQuranRadio(stationQuery)
	if !ok {
		return QuranRadioStation{}, fmt.Errorf("stasiun Radio Al-Quran '%s' tidak ditemukan", stationQuery)
	}
	if a.btActive.Load() {
		a.setBluetoothModeWithFeedback(false, false)
	}
	if a.media != nil {
		a.media.PlayURL(st.URL, st.Name, "quran_radio", false)
	}
	a.quran.MarkRadioPlaying(st)
	if a.library != nil {
		a.library.RecordHistory(MediaItem{
			ID:         "radio:" + st.ID,
			Kind:       "radio",
			Title:      st.Name,
			Artist:     st.Reciter + " • " + st.Style,
			StationID:  st.ID,
			StationURL: st.URL,
		}, "quran_radio", "")
	}
	a.mediaStartedInSess.Store(1)
	if a.State() == StateStandby && a.player != nil {
		a.setState(StateMediaPlaying)
	}
	return st, nil
}

func (a *ClovaApp) quranNext() (SurahInfo, QariInfo, string, error) {
	if a.quran == nil {
		return SurahInfo{}, QariInfo{}, "", fmt.Errorf("layanan Al-Qur'an belum siap")
	}
	nextNum := a.quran.NextSurahNumber()
	return a.playQuranSurah(strconv.Itoa(nextNum), "")
}

func (a *ClovaApp) quranPrev() (SurahInfo, QariInfo, string, error) {
	if a.quran == nil {
		return SurahInfo{}, QariInfo{}, "", fmt.Errorf("layanan Al-Qur'an belum siap")
	}
	prevNum := a.quran.PrevSurahNumber()
	return a.playQuranSurah(strconv.Itoa(prevNum), "")
}

// ---------- v1.5.0 Standalone MCP Voice Tools ----------

func (a *ClovaApp) v150MCPTools() []map[string]any {
	return []map[string]any{
		{
			"name":        "self.weather.get",
			"description": "Cek prakiraan cuaca standalone (saat ini, per jam, besok, dan beberapa hari ke depan) untuk lokasi default perangkat atau kota tertentu melalui suara.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"location": map[string]any{"type": "string", "description": "Nama kota/kecamatan (kosongkan untuk lokasi default perangkat)."},
					"scope":    map[string]any{"type": "string", "description": "now, hourly, tomorrow, forecast, atau all"},
					"days":     map[string]any{"type": "integer", "minimum": 1, "maximum": 7},
				},
			},
		},
		{
			"name":        "self.weather.set_location",
			"description": "Atur lokasi default perangkat untuk prakiraan cuaca dan jadwal salat.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"location": map[string]any{"type": "string", "description": "Nama kota (misal Jakarta, Bandung, Surabaya)."},
				},
				"required": []string{"location"},
			},
		},
		{
			"name":        "self.alarm.manage",
			"description": "Kelola alarm, timer/countdown, dan pengingat (reminder) lokal di perangkat: action=add, list, update, delete, dismiss, snooze.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action":       map[string]any{"type": "string", "description": "add, list, update, delete, dismiss, snooze"},
					"kind":         map[string]any{"type": "string", "description": "alarm, timer, atau reminder"},
					"id":           map[string]any{"type": "string", "description": "ID atau label jadwal (untuk update/delete)"},
					"time":         map[string]any{"type": "string", "description": "Jam HH:MM (misal 05:30)"},
					"duration_sec": map[string]any{"type": "integer", "description": "Durasi timer dalam detik"},
					"repeat":       map[string]any{"type": "string", "description": "once, daily, atau days"},
					"days":         map[string]any{"type": "string", "description": "Daftar hari dipisah koma (misal senin,rabu,jumat)"},
					"label":        map[string]any{"type": "string"},
					"message":      map[string]any{"type": "string", "description": "Pesan pengingat"},
					"enabled":      map[string]any{"type": "boolean"},
					"minutes":      map[string]any{"type": "integer", "description": "Durasi snooze dalam menit (default 5)"},
				},
				"required": []string{"action"},
			},
		},
		{
			"name":        "self.quran.play",
			"description": "Putar murottal Al-Qur'an streaming (114 surah) berdasarkan nama surah, variasi penyebutan bahasa Indonesia, atau nomor surah (1-114), dengan pilihan qari.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"surah": map[string]any{"type": "string", "description": "Nama surah (misal Al-Fatihah, Yasin, Al-Kahfi, Al-Mulk, Ar-Rahman) atau nomor 1-114."},
					"qari":  map[string]any{"type": "string", "description": "Opsional: alafasy, abdulbasit, sudais, muaiqly, ghamdi"},
				},
				"required": []string{"surah"},
			},
		},
		{
			"name":        "self.quran.play_radio",
			"description": "Putar Radio Al-Quran 24 jam nonstop (stream legal publik MP3Quran.net) menggunakan media engine perangkat: pilihan Utama/Multi-Qari, Mishary Alafasy, Abdul Basit (Murattal/Mujawwad), Maher Al-Muaiqly, Saad Al-Ghamdi, Al-Husary, Al-Minshawi, atau Tarateel.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"station": map[string]any{"type": "string", "description": "Nama atau ID stasiun Radio Al-Quran 24 jam (kosongkan untuk Radio Al-Quran Utama 24 Jam, atau misal alafasy, abdulbasit, maher, ghamdi, husary, minshawi, tarateel)."},
				},
			},
		},
		{
			"name":        "self.quran.control",
			"description": "Kontrol pemutaran Al-Qur'an, Radio Al-Quran 24 jam, dan pilihan qari: action=pause, resume, stop, next, previous, list_qari, set_qari, list_radio, play_radio, status.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action":  map[string]any{"type": "string", "description": "pause, resume, stop, next, previous, list_qari, set_qari, list_radio, play_radio, status"},
					"qari":    map[string]any{"type": "string", "description": "ID atau nama qari (untuk set_qari)"},
					"station": map[string]any{"type": "string", "description": "ID atau nama stasiun Radio Al-Quran 24 jam (untuk play_radio)"},
				},
				"required": []string{"action"},
			},
		},
		{
			"name":        "self.prayer.get",
			"description": "Hitung jadwal salat lokal (Subuh, Terbit, Dzuhur, Ashar, Maghrib, Isya, Imsak) sesuai lokasi dan metode perhitungan (default Kemenag RI).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"date": map[string]any{"type": "string", "description": "today, tomorrow, atau YYYY-MM-DD"},
				},
			},
		},
		{
			"name":        "self.prayer.set_azan",
			"description": "Aktifkan atau matikan azan otomatis per waktu salat (default OFF) atau ubah metode perhitungan jadwal salat.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"prayer":  map[string]any{"type": "string", "description": "subuh, dzuhur, ashar, maghrib, isya, atau all"},
					"enabled": map[string]any{"type": "boolean"},
					"method":  map[string]any{"type": "string", "description": "kemenag, muhammadiyah, mwl, umm_al_qura, egypt, isna"},
				},
			},
		},
	}
}

func (a *ClovaApp) executeV150MCPTool(name string, args map[string]any) (map[string]any, bool) {
	switch name {
	case "self.weather.get":
		if a.weather == nil {
			return map[string]any{"ok": false, "error": "layanan cuaca tidak aktif"}, true
		}
		loc, _ := args["location"].(string)
		scope, _ := args["scope"].(string)
		days, _ := asIntArg(args, "days")
		if days <= 0 {
			days = 5
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		res, err := a.weather.GetWeather(ctx, loc, scope, days)
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error()}, true
		}
		return res, true

	case "self.weather.set_location":
		if a.weather == nil {
			return map[string]any{"ok": false, "error": "layanan cuaca tidak aktif"}, true
		}
		locName, _ := args["location"].(string)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		saved, err := a.weather.SetLocation(ctx, WeatherLocation{Name: locName})
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error()}, true
		}
		return map[string]any{"ok": true, "location": saved, "message": fmt.Sprintf("Lokasi default diatur ke %s.", saved.Name)}, true

	case "self.alarm.manage":
		if a.scheduler == nil {
			return map[string]any{"ok": false, "error": "scheduler tidak aktif"}, true
		}
		act := strings.ToLower(strings.TrimSpace(fmt.Sprint(args["action"])))
		switch act {
		case "list", "show", "get":
			kind, _ := args["kind"].(string)
			return a.scheduler.List(kind), true
		case "dismiss", "stop", "off", "mute":
			stopped := a.scheduler.Dismiss()
			return map[string]any{"ok": true, "dismissed": stopped, "message": "Alarm dimatikan."}, true
		case "snooze":
			mins, _ := asIntArg(args, "minutes")
			until, ok := a.scheduler.Snooze(mins)
			if !ok {
				return map[string]any{"ok": false, "message": "Tidak ada alarm yang sedang berbunyi."}, true
			}
			return map[string]any{"ok": true, "snooze_until": until.Format("15:04"), "message": fmt.Sprintf("Alarm ditunda sampai %s.", until.Format("15:04"))}, true
		case "delete", "cancel", "remove", "clear":
			idOrLbl, _ := args["id"].(string)
			if idOrLbl == "" {
				idOrLbl, _ = args["label"].(string)
			}
			rem, ok := a.scheduler.Delete(idOrLbl)
			if !ok {
				return map[string]any{"ok": false, "error": "jadwal tidak ditemukan"}, true
			}
			return map[string]any{"ok": true, "removed": rem, "message": fmt.Sprintf("Jadwal %s dibatalkan.", rem.Label)}, true
		case "update", "edit", "toggle":
			id, _ := args["id"].(string)
			var enPtr *bool
			if v, ok := args["enabled"].(bool); ok {
				enPtr = &v
			}
			var lblPtr, msgPtr *string
			if v, ok := args["label"].(string); ok && v != "" {
				lblPtr = &v
			}
			if v, ok := args["message"].(string); ok && v != "" {
				msgPtr = &v
			}
			var hPtr, mPtr *int
			if ts, ok := args["time"].(string); ok && ts != "" {
				if h, m, ok2 := parseHHMM(ts); ok2 {
					hPtr, mPtr = &h, &m
				}
			}
			var repPtr *RepeatRule
			if rs, ok := args["repeat"].(string); ok && rs != "" {
				rr := RepeatRule(strings.ToLower(strings.TrimSpace(rs)))
				repPtr = &rr
			}
			days := parseDaysArg(args["days"])
			upd, err := a.scheduler.Update(id, enPtr, lblPtr, msgPtr, hPtr, mPtr, repPtr, days)
			if err != nil {
				return map[string]any{"ok": false, "error": err.Error()}, true
			}
			return map[string]any{"ok": true, "item": upd, "message": fmt.Sprintf("Jadwal %s diperbarui.", upd.Label)}, true
		case "add", "set", "create", "start", "":
			dsec, hasDsec := asIntArg(args, "duration_sec")
			if !hasDsec || dsec <= 0 {
				if mins, ok := asIntArg(args, "minutes"); ok && mins > 0 && strArg(args, "time") == "" {
					dsec = mins * 60
					hasDsec = true
				}
			}
			kind := ScheduleKind(strings.ToLower(strings.TrimSpace(fmt.Sprint(args["kind"]))))
			if kind == "" || kind == "<nil>" {
				if hasDsec && dsec > 0 {
					kind = KindTimer
				} else if msg, _ := args["message"].(string); strings.TrimSpace(msg) != "" {
					kind = KindReminder
				} else {
					kind = KindAlarm
				}
			}
			it := ScheduleItem{
				Kind:    kind,
				Label:   strArg(args, "label"),
				Message: strArg(args, "message"),
				Repeat:  RepeatRule(strings.ToLower(strArg(args, "repeat"))),
				Days:    parseDaysArg(args["days"]),
			}
			if hasDsec && dsec > 0 {
				it.DurationSec = dsec
			}
			if ts := strArg(args, "time"); ts != "" {
				if h, m, ok := parseHHMM(ts); ok {
					it.Hour, it.Minute = h, m
				}
			}
			saved, err := a.scheduler.Add(it)
			if err != nil {
				return map[string]any{"ok": false, "error": err.Error()}, true
			}
			return map[string]any{"ok": true, "item": saved, "message": fmt.Sprintf("%s berhasil dipasang.", saved.Label)}, true
		default:
			return map[string]any{"ok": false, "error": "action harus add, list, update, delete, dismiss, atau snooze"}, true
		}

	case "self.quran.play":
		a.mcpMediaHandledInTurn.Store(true)
		a.pendingVoiceSTT.Store("")
		surah := strArg(args, "surah")
		qari := strArg(args, "qari")
		su, qi, url, err := a.playQuranSurah(surah, qari)
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error()}, true
		}
		return map[string]any{
			"ok":      true,
			"state":   "playing",
			"surah":   su,
			"qari":    qi,
			"url":     url,
			"message": fmt.Sprintf("Memutar Surah %s (%d ayat) oleh %s.", su.Name, su.Ayahs, qi.Name),
		}, true

	case "self.quran.play_radio":
		a.mcpMediaHandledInTurn.Store(true)
		a.pendingVoiceSTT.Store("")
		station := strArg(args, "station")
		st, err := a.playQuranRadio(station)
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error()}, true
		}
		return map[string]any{
			"ok":      true,
			"state":   "playing",
			"mode":    "radio",
			"radio":   st,
			"message": fmt.Sprintf("Memutar %s (%s).", st.Name, st.Reciter),
		}, true

	case "self.quran.control":
		a.mcpMediaHandledInTurn.Store(true)
		a.pendingVoiceSTT.Store("")
		act := strings.ToLower(strArg(args, "action"))
		switch act {
		case "pause":
			return map[string]any{"ok": a.pauseGeniusMedia(), "state": "paused"}, true
		case "resume":
			return map[string]any{"ok": a.resumeGeniusMedia(), "state": "playing"}, true
		case "stop":
			a.stopGeniusMedia(true)
			if a.quran != nil {
				a.quran.MarkStopped()
			}
			return map[string]any{"ok": true, "state": "stopped"}, true
		case "next":
			su, qi, _, err := a.quranNext()
			if err != nil {
				return map[string]any{"ok": false, "error": err.Error()}, true
			}
			return map[string]any{"ok": true, "surah": su, "qari": qi, "message": fmt.Sprintf("Memutar surah berikutnya: %s.", su.Name)}, true
		case "previous", "prev":
			su, qi, _, err := a.quranPrev()
			if err != nil {
				return map[string]any{"ok": false, "error": err.Error()}, true
			}
			return map[string]any{"ok": true, "surah": su, "qari": qi, "message": fmt.Sprintf("Memutar surah sebelumnya: %s.", su.Name)}, true
		case "list_qari":
			return map[string]any{"ok": true, "qaris": a.quran.ListQaris(), "current": a.quran.GetQari()}, true
		case "set_qari":
			qi, err := a.quran.SetQari(strArg(args, "qari"))
			if err != nil {
				return map[string]any{"ok": false, "error": err.Error()}, true
			}
			return map[string]any{"ok": true, "qari": qi, "message": fmt.Sprintf("Qari diatur ke %s.", qi.Name)}, true
		case "list_radio":
			return map[string]any{"ok": true, "radios": a.quran.ListRadioStations()}, true
		case "play_radio":
			st, err := a.playQuranRadio(strArg(args, "station"))
			if err != nil {
				return map[string]any{"ok": false, "error": err.Error()}, true
			}
			return map[string]any{"ok": true, "state": "playing", "mode": "radio", "radio": st, "message": fmt.Sprintf("Memutar %s.", st.Name)}, true
		case "status":
			return map[string]any{"ok": true, "quran": a.quran.StatusMap()}, true
		default:
			return map[string]any{"ok": false, "error": "action quran tidak valid"}, true
		}

	case "self.prayer.get":
		if a.prayer == nil {
			return map[string]any{"ok": false, "error": "layanan jadwal salat tidak aktif"}, true
		}
		target := time.Now().In(a.prayer.LocationTZ())
		ds := strings.ToLower(strArg(args, "date"))
		if ds == "tomorrow" || ds == "besok" {
			target = target.Add(24 * time.Hour)
		} else if len(ds) == 10 {
			if parsed, err := time.ParseInLocation("2006-01-02", ds, a.prayer.LocationTZ()); err == nil {
				target = parsed
			}
		}
		pt := a.prayer.Calculate(target)
		return map[string]any{
			"ok":      true,
			"prayer":  pt,
			"message": fmt.Sprintf("Jadwal salat %s (%s): Subuh %s, Dzuhur %s, Ashar %s, Maghrib %s, Isya %s.", pt.Location.Name, pt.Date, pt.Subuh, pt.Dzuhur, pt.Ashar, pt.Maghrib, pt.Isya),
		}, true

	case "self.prayer.set_azan":
		if a.prayer == nil {
			return map[string]any{"ok": false, "error": "layanan jadwal salat tidak aktif"}, true
		}
		method := strArg(args, "method")
		var azanUpd map[string]bool
		if pKey := strArg(args, "prayer"); pKey != "" {
			if en, ok := args["enabled"].(bool); ok {
				azanUpd = map[string]bool{pKey: en}
			}
		}
		cfg, err := a.prayer.UpdateConfig(nil, method, azanUpd)
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error()}, true
		}
		return map[string]any{"ok": true, "config": cfg, "message": "Pengaturan jadwal salat dan azan diperbarui."}, true
	}
	return nil, false
}

func strArg(args map[string]any, key string) string {
	s, _ := args[key].(string)
	return strings.TrimSpace(s)
}

// ---------- v1.5.0 Local HTTPS API Routes (for Android Controller v1.5.0) ----------

func (a *ClovaApp) registerV150Routes(mux *http.ServeMux) {
	// 1. Weather & Location
	mux.HandleFunc("/api/v1/weather", func(w http.ResponseWriter, r *http.Request) {
		if a.weather == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "weather service unavailable"})
			return
		}
		loc := strings.TrimSpace(r.URL.Query().Get("location"))
		scope := strings.TrimSpace(r.URL.Query().Get("scope"))
		days, _ := strconv.Atoi(r.URL.Query().Get("days"))
		res, err := a.weather.GetWeather(r.Context(), loc, scope, days)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
	})

	mux.HandleFunc("/api/v1/weather/geocode", func(w http.ResponseWriter, r *http.Request) {
		if a.weather == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "weather service unavailable"})
			return
		}
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		if q == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "parameter q diperlukan"})
			return
		}
		res, err := a.weather.Geocode(r.Context(), q, 5)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
	})

	mux.HandleFunc("/api/v1/weather/location", func(w http.ResponseWriter, r *http.Request) {
		if a.weather == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "weather service unavailable"})
			return
		}
		if r.Method == http.MethodGet {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "location": a.weather.GetLocation()})
			return
		}
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use GET or POST"})
			return
		}
		var req WeatherLocation
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		saved, err := a.weather.SetLocation(r.Context(), req)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "location": saved})
	})

	// 2. Alarms, Timers & Reminders
	mux.HandleFunc("/api/v1/alarms", func(w http.ResponseWriter, r *http.Request) {
		if a.scheduler == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "scheduler unavailable"})
			return
		}
		if r.Method == http.MethodGet {
			writeJSON(w, http.StatusOK, a.scheduler.List(r.URL.Query().Get("kind")))
			return
		}
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use GET or POST"})
			return
		}
		var req struct {
			Kind        ScheduleKind `json:"kind"`
			Label       string       `json:"label"`
			Message     string       `json:"message"`
			Repeat      RepeatRule   `json:"repeat"`
			Time        string       `json:"time"`
			Hour        int          `json:"hour"`
			Minute      int          `json:"minute"`
			Days        []int        `json:"days"`
			DurationSec int          `json:"duration_sec"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		h, m := req.Hour, req.Minute
		if req.Time != "" {
			if ph, pm, ok := parseHHMM(req.Time); ok {
				h, m = ph, pm
			}
		}
		saved, err := a.scheduler.Add(ScheduleItem{
			Kind:        req.Kind,
			Label:       req.Label,
			Message:     req.Message,
			Repeat:      req.Repeat,
			Hour:        h,
			Minute:      m,
			Days:        req.Days,
			DurationSec: req.DurationSec,
		})
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": saved})
	})

	mux.HandleFunc("/api/v1/alarms/update", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || a.scheduler == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		var req struct {
			ID      string      `json:"id"`
			Enabled *bool       `json:"enabled"`
			Label   *string     `json:"label"`
			Message *string     `json:"message"`
			Time    string      `json:"time"`
			Repeat  *RepeatRule `json:"repeat"`
			Days    []int       `json:"days"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		var hPtr, mPtr *int
		if req.Time != "" {
			if ph, pm, ok := parseHHMM(req.Time); ok {
				hPtr, mPtr = &ph, &pm
			}
		}
		upd, err := a.scheduler.Update(req.ID, req.Enabled, req.Label, req.Message, hPtr, mPtr, req.Repeat, req.Days)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": upd})
	})

	mux.HandleFunc("/api/v1/alarms/delete", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || a.scheduler == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		var req struct {
			ID string `json:"id"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		rem, ok := a.scheduler.Delete(req.ID)
		writeJSON(w, http.StatusOK, map[string]any{"ok": ok, "removed": rem})
	})

	mux.HandleFunc("/api/v1/alarms/dismiss", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || a.scheduler == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "dismissed": a.scheduler.Dismiss()})
	})

	mux.HandleFunc("/api/v1/alarms/snooze", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || a.scheduler == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		var req struct {
			Minutes int `json:"minutes"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 512)).Decode(&req)
		until, ok := a.scheduler.Snooze(req.Minutes)
		writeJSON(w, http.StatusOK, map[string]any{"ok": ok, "snooze_until": until.Format("15:04")})
	})

	mux.HandleFunc("/api/v1/alarms/volume", func(w http.ResponseWriter, r *http.Request) {
		if a.scheduler == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "scheduler unavailable"})
			return
		}
		if r.Method == http.MethodGet {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "alarm_volume": a.scheduler.GetAlarmVolume()})
			return
		}
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use GET or POST"})
			return
		}
		var req struct {
			Volume int `json:"volume"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		v := a.scheduler.SetAlarmVolume(req.Volume)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "alarm_volume": v})
	})

	mux.HandleFunc("/api/v1/alarms/test", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || a.scheduler == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		var req struct {
			Kind string `json:"kind"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 512)).Decode(&req)
		k := ScheduleKind(strings.ToLower(strings.TrimSpace(req.Kind)))
		if k != KindAlarm && k != KindTimer && k != KindReminder {
			k = KindAlarm
		}
		a.scheduler.TriggerPreview(context.Background(), RingingEvent{
			ID:        "alarm_preview_" + string(k),
			Kind:      k,
			Label:     "Uji Suara " + strings.Title(string(k)),
			Message:   "Pratinjau suara alarm Clova Hybrid v1.5.1",
			StartedAt: time.Now().Unix(),
		}, 10*time.Second)
		writeJSON(w, http.StatusAccepted, map[string]any{
			"ok":           true,
			"kind":         k,
			"alarm_volume": a.scheduler.GetAlarmVolume(),
			"message":      "Memutar pratinjau suara alarm.",
		})
	})

	// 3. Al-Qur'an
	mux.HandleFunc("/api/v1/quran/catalog", func(w http.ResponseWriter, r *http.Request) {
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		items := SearchCatalog(q)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(items), "surahs": items})
	})

	mux.HandleFunc("/api/v1/quran/qaris", func(w http.ResponseWriter, r *http.Request) {
		if a.quran == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "quran unavailable"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "qaris": a.quran.ListQaris(), "current": a.quran.GetQari()})
	})

	mux.HandleFunc("/api/v1/quran/radios", func(w http.ResponseWriter, r *http.Request) {
		if a.quran == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "quran unavailable"})
			return
		}
		radios := a.quran.ListRadioStations()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(radios), "radios": radios})
	})

	mux.HandleFunc("/api/v1/quran/radio/play", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		var req struct {
			Station string `json:"station"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req)
		st, err := a.playQuranRadio(req.Station)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "radio": st, "url": st.URL})
	})

	mux.HandleFunc("/api/v1/quran/status", func(w http.ResponseWriter, r *http.Request) {
		if a.quran == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "quran unavailable"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "quran": a.quran.StatusMap()})
	})

	mux.HandleFunc("/api/v1/quran/play", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		var req struct {
			Surah string `json:"surah"`
			Qari  string `json:"qari"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		su, qi, url, err := a.playQuranSurah(req.Surah, req.Qari)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "surah": su, "qari": qi, "url": url})
	})

	mux.HandleFunc("/api/v1/quran/qari", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || a.quran == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		var req struct {
			Qari string `json:"qari"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		qi, err := a.quran.SetQari(req.Qari)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "qari": qi})
	})

	mux.HandleFunc("/api/v1/quran/next", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		su, qi, url, err := a.quranNext()
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "surah": su, "qari": qi, "url": url})
	})

	mux.HandleFunc("/api/v1/quran/previous", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		su, qi, url, err := a.quranPrev()
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "surah": su, "qari": qi, "url": url})
	})

	// 4. Prayer Times & Auto-Azan
	mux.HandleFunc("/api/v1/prayer/times", func(w http.ResponseWriter, r *http.Request) {
		if a.prayer == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "prayer service unavailable"})
			return
		}
		target := time.Now().In(a.prayer.LocationTZ())
		if ds := strings.TrimSpace(r.URL.Query().Get("date")); len(ds) == 10 {
			if parsed, err := time.ParseInLocation("2006-01-02", ds, a.prayer.LocationTZ()); err == nil {
				target = parsed
			}
		}
		pt := a.prayer.Calculate(target)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "prayer": pt, "methods": prayerMethods})
	})

	mux.HandleFunc("/api/v1/prayer/config", func(w http.ResponseWriter, r *http.Request) {
		if a.prayer == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "prayer service unavailable"})
			return
		}
		if r.Method == http.MethodGet {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "config": a.prayer.GetConfig(), "methods": prayerMethods})
			return
		}
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use GET or POST"})
			return
		}
		var req struct {
			Location    *WeatherLocation `json:"location"`
			Method      string           `json:"method"`
			AzanEnabled map[string]bool  `json:"azan_enabled"`
			AzanVolume  *int             `json:"azan_volume"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		cfg, err := a.prayer.UpdateConfigWithVolume(req.Location, req.Method, req.AzanEnabled, req.AzanVolume)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "config": cfg})
	})

	mux.HandleFunc("/api/v1/prayer/test_azan", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "use POST"})
			return
		}
		ev := RingingEvent{
			ID:        "azan_preview",
			Kind:      KindAzan,
			Label:     "Uji Azan",
			Message:   "Pratinjau audio azan lokal Clova Hybrid v1.5.1",
			StartedAt: time.Now().Unix(),
		}
		if a.scheduler != nil {
			a.scheduler.TriggerPreview(context.Background(), ev, 20*time.Second)
		} else {
			go a.handleSchedulerFire(context.Background(), ev)
		}
		vol := defaultAzanVolume
		custom := ""
		if a.prayer != nil {
			cfg := a.prayer.GetConfig()
			vol = cfg.AzanVolume
			custom = cfg.CustomAudio
		}
		writeJSON(w, http.StatusAccepted, map[string]any{
			"ok":          true,
			"azan_volume": vol,
			"audio_file":  resolveLocalAzanAudioPath(custom),
			"message":     "Memutar pratinjau audio azan.",
		})
	})
}
