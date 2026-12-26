package com.clovagenius.app.network

import com.clovagenius.app.model.*
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import java.io.BufferedReader
import java.io.InputStreamReader
import java.net.HttpURLConnection
import java.net.URL
import java.net.URLEncoder
import java.security.MessageDigest
import java.security.SecureRandom
import java.security.cert.CertificateException
import java.security.cert.X509Certificate
import javax.crypto.Mac
import javax.crypto.spec.SecretKeySpec
import javax.net.ssl.HostnameVerifier
import javax.net.ssl.HttpsURLConnection
import javax.net.ssl.SSLContext
import javax.net.ssl.X509TrustManager

data class ApiResult<T>(
    val ok: Boolean,
    val data: T? = null,
    val error: String = "",
    val httpCode: Int = 0
)

/**
 * Local-first HTTP/HTTPS client for Clova Genius Local API v1 (no Genius cloud server required).
 * Enforces per-device Bearer token and SHA-256 TLS certificate fingerprint pinning on Stage 7 HTTPS.
 */
object ClovaApiClient {

    private fun certSha256Hex(cert: X509Certificate): String {
        val digest = MessageDigest.getInstance("SHA-256").digest(cert.encoded)
        return digest.joinToString("") { "%02x".format(it) }
    }

    private fun hmacSha256Hex(key: String, msg: String): String {
        val mac = Mac.getInstance("HmacSHA256")
        mac.init(SecretKeySpec(key.toByteArray(Charsets.UTF_8), "HmacSHA256"))
        return mac.doFinal(msg.toByteArray(Charsets.UTF_8)).joinToString("") { "%02x".format(it) }
    }

    private fun randomHexNonce(bytes: Int = 16): String {
        val b = ByteArray(bytes)
        SecureRandom().nextBytes(b)
        return b.joinToString("") { "%02x".format(it) }
    }

    private fun configureTls(conn: HttpsURLConnection, expectedSha256: String, onObservedSha256: ((String) -> Unit)? = null) {
        val tm = object : X509TrustManager {
            override fun checkClientTrusted(chain: Array<out X509Certificate>?, authType: String?) {}
            override fun checkServerTrusted(chain: Array<out X509Certificate>?, authType: String?) {
                val leaf = chain?.firstOrNull() ?: throw CertificateException("Sertifikat TLS Clova kosong")
                val actual = certSha256Hex(leaf)
                onObservedSha256?.invoke(actual)
                if (expectedSha256.length == 64 && !actual.equals(expectedSha256, ignoreCase = true)) {
                    throw CertificateException("Fingerprint TLS tidak cocok! Kemungkinan perangkat berbeda atau MITM.")
                }
            }
            override fun getAcceptedIssuers(): Array<X509Certificate> = emptyArray()
        }
        val ctx = SSLContext.getInstance("TLS")
        ctx.init(null, arrayOf(tm), SecureRandom())
        conn.sslSocketFactory = ctx.socketFactory
        // LAN IP-based self-signed cert verified strictly via SHA-256 DER fingerprint pin above
        conn.hostnameVerifier = HostnameVerifier { _, _ -> true }
    }

    private suspend fun requestJson(
        baseUrl: String,
        path: String,
        method: String = "GET",
        token: String = "",
        body: JSONObject? = null,
        timeoutMs: Int = 5000,
        tlsSha256: String = "",
        onObservedSha256: ((String) -> Unit)? = null
    ): ApiResult<JSONObject> = withContext(Dispatchers.IO) {
        // Hard anti-downgrade guard: Stage 7 LAN client NEVER sends credentials or controls over plaintext HTTP!
        if (!baseUrl.startsWith("https://", ignoreCase = true)) {
            return@withContext ApiResult(false, error = "Diblokir: koneksi wajib HTTPS TLS (downgrade HTTP dilarang)", httpCode = 0)
        }
        var conn: HttpURLConnection? = null
        try {
            val url = URL(baseUrl.trimEnd('/') + path)
            conn = (url.openConnection() as HttpURLConnection).apply {
                if (this is HttpsURLConnection) {
                    configureTls(this, tlsSha256, onObservedSha256)
                }
                requestMethod = method
                connectTimeout = timeoutMs
                readTimeout = timeoutMs
                setRequestProperty("Accept", "application/json")
                if (token.isNotBlank()) {
                    setRequestProperty("Authorization", "Bearer $token")
                }
                if (body != null) {
                    doOutput = true
                    setRequestProperty("Content-Type", "application/json; charset=utf-8")
                    outputStream.use { os ->
                        os.write(body.toString().toByteArray(Charsets.UTF_8))
                    }
                }
            }
            val code = conn.responseCode
            val stream = if (code in 200..299) conn.inputStream else (conn.errorStream ?: conn.inputStream)
            val text = stream?.use { BufferedReader(InputStreamReader(it, Charsets.UTF_8)).readText() } ?: "{}"
            val obj = runCatching { JSONObject(text) }.getOrElse { JSONObject() }
            if (code in 200..299 && obj.optBoolean("ok", true)) {
                ApiResult(ok = true, data = obj, httpCode = code)
            } else {
                val msg = obj.optString("error", "HTTP $code")
                ApiResult(ok = false, data = obj, error = msg, httpCode = code)
            }
        } catch (e: Exception) {
            ApiResult(ok = false, error = e.message ?: "Koneksi ke Clova gagal", httpCode = 0)
        } finally {
            conn?.disconnect()
        }
    }

    private suspend fun requestDevice(
        d: ClovaDevice,
        path: String,
        method: String = "GET",
        body: JSONObject? = null,
        timeoutMs: Int = 5000
    ): ApiResult<JSONObject> = requestJson(
        baseUrl = d.baseUrl,
        path = path,
        method = method,
        token = d.token,
        body = body,
        timeoutMs = timeoutMs,
        tlsSha256 = d.tlsSha256
    )

    suspend fun probeDiscoveryInfo(host: String, port: Int = 18443, expectedSha256: String = ""): ApiResult<DiscoveredClova> {
        var observedFp = ""
        val r = requestJson(
            baseUrl = "https://$host:$port",
            path = "/api/v1/discovery/info",
            timeoutMs = 3000,
            tlsSha256 = expectedSha256,
            onObservedSha256 = { observedFp = it }
        )
        if (!r.ok || r.data == null) return ApiResult(false, error = r.error, httpCode = r.httpCode)
        val o = r.data
        val bodyFp = o.optString("tls_sha256", "")
        if (observedFp.length != 64) {
            return ApiResult(false, error = "Fingerprint TLS perangkat tidak terverifikasi", httpCode = 0)
        }
        if (bodyFp.length == 64 && !observedFp.equals(bodyFp, ignoreCase = true)) {
            return ApiResult(false, error = "Ketidakcocokan sertifikat TLS vs metadata perangkat (indikasi MITM)", httpCode = 0)
        }
        return ApiResult(
            ok = true,
            data = DiscoveredClova(
                deviceId = o.optString("device_id", host),
                name = o.optString("name", "Clova ON+"),
                host = host,
                port = o.optInt("tls_port", port),
                model = o.optString("model", "Clova ON+"),
                version = o.optString("version", ""),
                state = o.optString("state", "STANDBY"),
                pairRequired = o.optBoolean("pair_required", true),
                tls = true,
                tlsSha256 = observedFp,
                pairWindowActive = o.optBoolean("pair_window_active", false),
                pairWindowRemainingSec = o.optInt("pair_window_remaining_sec", 0)
            ),
            httpCode = r.httpCode
        )
    }

    /**
     * Performs TLS Channel-Bound HMAC-SHA256 pairing:
     * 1. Probes HTTPS first to observe the actual leaf cert SHA-256 directly from the TLS handshake.
     * 2. Computes client_proof = HMAC-SHA256(PIN, "CLOVA_CLIENT_V2|" + observedFp + "|" + nonce)
     *    so the plaintext PIN is NEVER sent over an unverified TLS session.
     * 3. Verifies server_proof = HMAC-SHA256(PIN, "CLOVA_SERVER_V2|" + device_id + "|" + observedFp + "|" + nonce + "|" + token)
     *    before pinning observedFp and storing the per-device Bearer token.
     */
    suspend fun pairDevice(host: String, port: Int, udpHintSha256: String, pin: String, clientName: String): ApiResult<ClovaDevice> {
        val probe = probeDiscoveryInfo(host, port, expectedSha256 = udpHintSha256)
        if (!probe.ok || probe.data == null) {
            return ApiResult(false, error = "Verifikasi TLS awal gagal: ${probe.error}", httpCode = probe.httpCode)
        }
        val observedFp = probe.data.tlsSha256.lowercase()
        val cleanPin = pin.trim()
        val nonce = randomHexNonce(16)
        val clientProof = hmacSha256Hex(cleanPin, "CLOVA_CLIENT_V2|$observedFp|$nonce")

        val body = JSONObject().apply {
            put("client_proof", clientProof)
            put("client_nonce", nonce)
            put("tls_sha256", observedFp)
            put("client_name", clientName)
        }
        val r = requestJson(
            baseUrl = "https://$host:$port",
            path = "/api/v1/auth/pair",
            method = "POST",
            body = body,
            timeoutMs = 4500,
            tlsSha256 = observedFp
        )
        if (!r.ok || r.data == null) return ApiResult(false, error = r.error, httpCode = r.httpCode)
        val o = r.data
        val devId = o.optString("device_id", host)
        val token = o.optString("token")
        val srvProof = o.optString("server_proof").lowercase()
        val wantSrvProof = hmacSha256Hex(cleanPin, "CLOVA_SERVER_V2|$devId|$observedFp|$nonce|$token")
        if (srvProof.length != 64 || srvProof != wantSrvProof) {
            return ApiResult(false, error = "Bukti kriptografi server pairing tidak valid (dibatalkan demi keamanan)", httpCode = 0)
        }
        return ApiResult(
            ok = true,
            data = ClovaDevice(
                id = devId,
                name = o.optString("name", "Clova ON+"),
                host = host,
                port = port,
                useTls = true,
                tlsSha256 = observedFp,
                token = token,
                tokenId = o.optString("token_id"),
                model = o.optString("model", "Clova ON+"),
                firmware = o.optString("version", "")
            ),
            httpCode = r.httpCode
        )
    }

    suspend fun pairDevicePhysical(host: String, port: Int, udpHintSha256: String, clientName: String): ApiResult<ClovaDevice> {
        val probe = probeDiscoveryInfo(host, port, expectedSha256 = udpHintSha256)
        if (!probe.ok || probe.data == null) {
            return ApiResult(false, error = "Verifikasi TLS awal gagal: ${probe.error}", httpCode = probe.httpCode)
        }
        val observedFp = probe.data.tlsSha256.lowercase()
        val body = JSONObject().apply {
            put("physical_confirm", true)
            put("tls_sha256", observedFp)
            put("client_name", clientName)
        }
        val r = requestJson(
            baseUrl = "https://$host:$port",
            path = "/api/v1/auth/pair",
            method = "POST",
            body = body,
            timeoutMs = 4500,
            tlsSha256 = observedFp
        )
        if (!r.ok || r.data == null) return ApiResult(false, error = r.error, httpCode = r.httpCode)
        val o = r.data
        return ApiResult(
            ok = true,
            data = ClovaDevice(
                id = o.optString("device_id", host),
                name = o.optString("name", "Clova ON+"),
                host = host,
                port = port,
                useTls = true,
                tlsSha256 = observedFp,
                token = o.optString("token"),
                tokenId = o.optString("token_id"),
                model = o.optString("model", "Clova ON+"),
                firmware = o.optString("version", "")
            ),
            httpCode = r.httpCode
        )
    }

    suspend fun verifyToken(device: ClovaDevice): ApiResult<Boolean> {
        val r = requestDevice(device, "/api/v1/auth/verify", timeoutMs = 2500)
        return ApiResult(r.ok, data = r.ok, error = r.error, httpCode = r.httpCode)
    }

    suspend fun revokeToken(device: ClovaDevice): ApiResult<Boolean> {
        val body = JSONObject().apply {
            if (device.tokenId.isNotBlank()) put("token_id", device.tokenId)
        }
        val r = requestDevice(device, "/api/v1/auth/revoke", "POST", body = body)
        return ApiResult(r.ok, data = r.ok, error = r.error, httpCode = r.httpCode)
    }

    suspend fun fetchStatus(device: ClovaDevice): ApiResult<ClovaStatus> {
        val r = requestDevice(device, "/api/v1/status", timeoutMs = 3500)
        if (!r.ok || r.data == null) {
            return ApiResult(
                ok = false,
                data = ClovaStatus(online = false, authError = r.httpCode == 401),
                error = r.error,
                httpCode = r.httpCode
            )
        }
        val o = r.data
        val mediaObj = o.optJSONObject("media") ?: JSONObject()
        val npObj = o.optJSONObject("now_playing") ?: JSONObject()
        val libObj = o.optJSONObject("library") ?: JSONObject()
        val qObj = libObj.optJSONObject("queue") ?: JSONObject()
        val eqObj = o.optJSONObject("eq") ?: JSONObject()
        val balObj = o.optJSONObject("audio_balance") ?: JSONObject()
        val sysObj = o.optJSONObject("sys") ?: JSONObject()

        val upNextObj = npObj.optJSONObject("up_next")
        val np = NowPlayingInfo(
            state = mediaObj.optString("state", npObj.optString("state", "stopped")),
            playbackMode = mediaObj.optString("playback_mode", "stopped"),
            duckPercent = mediaObj.optInt("duck_percent", 0),
            kind = npObj.optString("kind", mediaObj.optString("kind", "")),
            id = npObj.optString("id", ""),
            title = npObj.optString("title", mediaObj.optString("title", "")),
            artist = npObj.optString("artist", ""),
            videoId = npObj.optString("video_id", mediaObj.optString("video_id", "")),
            stationId = npObj.optString("station_id", ""),
            icyTitle = mediaObj.optString("icy_title", npObj.optString("icy_title", "")),
            isFavorite = npObj.optBoolean("is_favorite", false),
            queueSource = npObj.optString("queue_source", qObj.optString("source", "")),
            queuePos = npObj.optInt("queue_pos", qObj.optInt("position", 0)),
            queueTotal = npObj.optInt("queue_total", qObj.optInt("total", 0)),
            shuffle = npObj.optBoolean("shuffle", qObj.optBoolean("shuffle", false)),
            repeat = npObj.optString("repeat", qObj.optString("repeat", "off")),
            hasNext = npObj.optBoolean("has_next", qObj.optBoolean("has_next", false)),
            hasPrev = npObj.optBoolean("has_prev", qObj.optBoolean("has_prev", false)),
            upNextTitle = upNextObj?.optString("title", "") ?: ""
        )

        val status = ClovaStatus(
            online = true,
            authError = false,
            deviceId = o.optString("device_id", device.id),
            name = o.optString("name", device.name),
            version = o.optString("version", ""),
            stage = o.optString("stage", "hybrid"),
            tlsEnabled = o.optBoolean("tls", device.useTls),
            tlsSha256 = o.optString("tls_sha256", device.tlsSha256),
            ramOnly = o.optBoolean("ram_only", false),
            state = o.optString("state", "STANDBY"),
            volume = o.optInt("volume", 45),
            micMuted = o.optBoolean("mic_muted", false),
            bluetooth = o.optBoolean("bluetooth", false),
            wsConnected = o.optBoolean("ws_connected", false),
            radioStationCount = o.optInt("radio_station_count", 0),
            playlistsCount = libObj.optInt("playlists_count", 0),
            favoritesCount = libObj.optInt("favorites_count", 0),
            historyCount = libObj.optInt("history_count", 0),
            nowPlaying = np,
            queue = parseQueue(qObj),
            eq = EQState(
                enabled = eqObj.optBoolean("enabled", true),
                preset = eqObj.optString("preset", "flat"),
                bassDb = eqObj.optDouble("bass_db", 0.0).toFloat(),
                midDb = eqObj.optDouble("mid_db", 0.0).toFloat(),
                trebleDb = eqObj.optDouble("treble_db", 0.0).toFloat(),
                preampDb = eqObj.optDouble("preamp_db", 0.0).toFloat(),
                dspAvgUs = eqObj.optDouble("dsp_avg_us", 0.0),
                limitedSamples = eqObj.optLong("limited_samples", 0L)
            ),
            audioBalance = AudioBalanceState(
                mediaGainDb = balObj.optDouble("media_gain_db", 1.5).toFloat(),
                assistantGainDb = balObj.optDouble("assistant_gain_db", -2.0).toFloat(),
                loudnessNorm = balObj.optBoolean("loudness_norm", true),
                targetRmsDbfs = balObj.optDouble("target_rms_dbfs", -12.0).toFloat(),
                liveMediaInRms = balObj.optDouble("live_media_in_rms_dbfs", -120.0),
                liveMediaOutRms = balObj.optDouble("live_media_out_rms_dbfs", -120.0),
                liveNormGainDb = balObj.optDouble("live_norm_gain_db", 0.0),
                mediaPeakDbfs = balObj.optDouble("media_peak_dbfs", -120.0),
                duckTarget = balObj.optDouble("duck_target", 1.0),
                duckCurrent = balObj.optDouble("duck_current", 1.0)
            ),
            health = DeviceHealth(
                memTotalKb = sysObj.optLong("mem_total_kb", 0L),
                memAvailableKb = sysObj.optLong("mem_available_kb", 0L),
                selfRssKb = sysObj.optLong("self_rss_kb", 0L),
                kwsRssKb = sysObj.optLong("kws_rss_kb", 0L),
                kwsPid = sysObj.optInt("kws_pid", 0),
                arecordPid = sysObj.optInt("arecord_pid", 0),
                cpuPercent = sysObj.optDouble("cpu_percent", 0.0),
                uptimeSec = sysObj.optLong("uptime_sec", 0L),
                load1m = sysObj.optDouble("load_1m", 0.0),
                wifiRssiDbm = sysObj.optInt("wifi_rssi_dbm", 0),
                health = sysObj.optString("health", "healthy")
            ),
            pendingActivationCode = o.optString("pending_activation_code", "")
        )
        return ApiResult(ok = true, data = status, httpCode = r.httpCode)
    }

    // ---------- Transport & Queue ----------

    suspend fun mediaPause(d: ClovaDevice) = requestDevice(d, "/api/v1/media/pause", "POST", JSONObject())
    suspend fun mediaResume(d: ClovaDevice) = requestDevice(d, "/api/v1/media/resume", "POST", JSONObject())
    suspend fun mediaStop(d: ClovaDevice) = requestDevice(d, "/api/v1/media/stop", "POST", JSONObject())
    suspend fun queueNext(d: ClovaDevice) = requestDevice(d, "/api/v1/queue/next", "POST", JSONObject(), timeoutMs = 20000)
    suspend fun queuePrev(d: ClovaDevice) = requestDevice(d, "/api/v1/queue/prev", "POST", JSONObject(), timeoutMs = 20000)
    suspend fun queueJump(d: ClovaDevice, index: Int) =
        requestDevice(d, "/api/v1/queue/jump", "POST", JSONObject().put("index", index), timeoutMs = 20000)
    suspend fun queueRemove(d: ClovaDevice, index: Int) =
        requestDevice(d, "/api/v1/queue/remove", "POST", JSONObject().put("index", index))
    suspend fun queueReorder(d: ClovaDevice, from: Int, to: Int) =
        requestDevice(d, "/api/v1/queue/reorder", "POST", JSONObject().put("from", from).put("to", to))
    suspend fun queueClear(d: ClovaDevice) = requestDevice(d, "/api/v1/queue/clear", "POST", JSONObject())

    suspend fun queueSetMode(d: ClovaDevice, shuffle: Boolean? = null, repeat: String? = null): ApiResult<JSONObject> {
        val body = JSONObject()
        if (shuffle != null) body.put("shuffle", shuffle)
        if (repeat != null) body.put("repeat", repeat)
        return requestDevice(d, "/api/v1/queue/mode", "POST", body)
    }

    suspend fun queueAddYouTube(d: ClovaDevice, item: YouTubeSearchItem, playNext: Boolean = false): ApiResult<JSONObject> {
        val body = JSONObject().apply {
            put("kind", "youtube")
            put("video_id", item.videoId)
            put("title", item.title)
            put("artist", item.channel)
            put("duration_sec", item.durationSec)
            put("play_next", playNext)
        }
        return requestDevice(d, "/api/v1/queue/add", "POST", body)
    }

    // ---------- YouTube & Radio ----------

    suspend fun searchYouTube(d: ClovaDevice, query: String, limit: Int = 8): ApiResult<List<YouTubeSearchItem>> {
        val enc = URLEncoder.encode(query.trim(), "UTF-8")
        val r = requestDevice(d, "/api/v1/youtube/search?q=$enc&limit=$limit", timeoutMs = 20000)
        if (!r.ok || r.data == null) return ApiResult(false, error = r.error, httpCode = r.httpCode)
        val arr = r.data.optJSONArray("results") ?: JSONArray()
        val list = mutableListOf<YouTubeSearchItem>()
        for (i in 0 until arr.length()) {
            val o = arr.getJSONObject(i)
            list.add(
                YouTubeSearchItem(
                    videoId = o.optString("video_id"),
                    title = o.optString("title"),
                    channel = o.optString("channel"),
                    durationSec = o.optLong("duration_sec", 0L),
                    durationText = o.optString("duration_text", "")
                )
            )
        }
        return ApiResult(true, list, httpCode = r.httpCode)
    }

    suspend fun playYouTube(d: ClovaDevice, videoId: String = "", query: String = ""): ApiResult<JSONObject> {
        val body = JSONObject().apply {
            if (videoId.isNotBlank()) put("video_id", videoId) else put("query", query)
        }
        return requestDevice(d, "/api/v1/media/play-yt", "POST", body, timeoutMs = 22000)
    }

    suspend fun fetchRadioStations(d: ClovaDevice): ApiResult<List<RadioStation>> {
        val r = requestDevice(d, "/api/v1/radio/stations")
        if (!r.ok || r.data == null) return ApiResult(false, error = r.error, httpCode = r.httpCode)
        val arr = r.data.optJSONArray("stations") ?: JSONArray()
        val list = mutableListOf<RadioStation>()
        for (i in 0 until arr.length()) {
            val o = arr.getJSONObject(i)
            list.add(
                RadioStation(
                    id = o.optString("id"),
                    name = o.optString("name"),
                    city = o.optString("city"),
                    genre = o.optString("genre"),
                    url = o.optString("url")
                )
            )
        }
        return ApiResult(true, list, httpCode = r.httpCode)
    }

    suspend fun playRadio(d: ClovaDevice, stationIdOrName: String) =
        requestDevice(d, "/api/v1/media/play-radio", "POST", JSONObject().put("station", stationIdOrName), timeoutMs = 10000)

    // ---------- Playlists, Favorites & History ----------

    suspend fun fetchPlaylists(d: ClovaDevice): ApiResult<List<LocalPlaylist>> {
        val r = requestDevice(d, "/api/v1/playlists")
        if (!r.ok || r.data == null) return ApiResult(false, error = r.error, httpCode = r.httpCode)
        val arr = r.data.optJSONArray("playlists") ?: JSONArray()
        val list = mutableListOf<LocalPlaylist>()
        for (i in 0 until arr.length()) {
            val o = arr.getJSONObject(i)
            list.add(
                LocalPlaylist(
                    id = o.optString("id"),
                    name = o.optString("name"),
                    items = parseMediaItems(o.optJSONArray("items")),
                    updatedAt = o.optLong("updated_at", 0L)
                )
            )
        }
        return ApiResult(true, list, httpCode = r.httpCode)
    }

    suspend fun createPlaylist(d: ClovaDevice, name: String) =
        requestDevice(d, "/api/v1/playlists", "POST", JSONObject().put("name", name))

    suspend fun deletePlaylist(d: ClovaDevice, id: String) =
        requestDevice(d, "/api/v1/playlists/delete", "POST", JSONObject().put("id", id))

    suspend fun addCurrentToPlaylist(d: ClovaDevice, playlistName: String) =
        requestDevice(
            d, "/api/v1/playlists/items/add", "POST",
            JSONObject().put("playlist", playlistName).put("current", true).put("auto_create", true)
        )

    suspend fun addYouTubeToPlaylist(d: ClovaDevice, playlistName: String, item: YouTubeSearchItem) =
        requestDevice(
            d, "/api/v1/playlists/items/add", "POST",
            JSONObject().apply {
                put("playlist", playlistName)
                put("video_id", item.videoId)
                put("title", item.title)
                put("artist", item.channel)
                put("duration_sec", item.durationSec)
                put("auto_create", true)
            }
        )

    suspend fun removePlaylistItem(d: ClovaDevice, playlistId: String, index: Int) =
        requestDevice(
            d, "/api/v1/playlists/items/remove", "POST",
            JSONObject().put("playlist", playlistId).put("index", index)
        )

    suspend fun playPlaylist(d: ClovaDevice, playlistIdOrName: String, shuffle: Boolean? = null): ApiResult<JSONObject> {
        val body = JSONObject().put("playlist", playlistIdOrName)
        if (shuffle != null) body.put("shuffle", shuffle)
        return requestDevice(d, "/api/v1/playlists/play", "POST", body, timeoutMs = 22000)
    }

    suspend fun fetchFavorites(d: ClovaDevice, kind: String = "all"): ApiResult<List<MediaItem>> {
        val r = requestDevice(d, "/api/v1/favorites?kind=$kind")
        if (!r.ok || r.data == null) return ApiResult(false, error = r.error, httpCode = r.httpCode)
        return ApiResult(true, parseMediaItems(r.data.optJSONArray("favorites")), httpCode = r.httpCode)
    }

    suspend fun addCurrentFavorite(d: ClovaDevice) =
        requestDevice(d, "/api/v1/favorites/add", "POST", JSONObject().put("current", true))

    suspend fun removeCurrentFavorite(d: ClovaDevice) =
        requestDevice(d, "/api/v1/favorites/remove", "POST", JSONObject().put("current", true))

    suspend fun addRadioFavorite(d: ClovaDevice, stationId: String) =
        requestDevice(d, "/api/v1/favorites/add", "POST", JSONObject().put("kind", "radio").put("station", stationId))

    suspend fun addYouTubeFavorite(d: ClovaDevice, item: YouTubeSearchItem) =
        requestDevice(
            d, "/api/v1/favorites/add", "POST",
            JSONObject().apply {
                put("kind", "youtube")
                put("video_id", item.videoId)
                put("title", item.title)
                put("artist", item.channel)
                put("duration_sec", item.durationSec)
            }
        )

    suspend fun removeFavorite(d: ClovaDevice, id: String) =
        requestDevice(d, "/api/v1/favorites/remove", "POST", JSONObject().put("id", id))

    suspend fun playFavorites(d: ClovaDevice, kind: String = "all", shuffle: Boolean? = null): ApiResult<JSONObject> {
        val body = JSONObject().put("kind", kind)
        if (shuffle != null) body.put("shuffle", shuffle)
        return requestDevice(d, "/api/v1/favorites/play", "POST", body, timeoutMs = 22000)
    }

    suspend fun fetchHistory(d: ClovaDevice, limit: Int = 30): ApiResult<List<HistoryItem>> {
        val r = requestDevice(d, "/api/v1/history?limit=$limit")
        if (!r.ok || r.data == null) return ApiResult(false, error = r.error, httpCode = r.httpCode)
        val arr = r.data.optJSONArray("history") ?: JSONArray()
        val list = mutableListOf<HistoryItem>()
        for (i in 0 until arr.length()) {
            val o = arr.getJSONObject(i)
            list.add(
                HistoryItem(
                    id = o.optString("id"),
                    kind = o.optString("kind"),
                    title = o.optString("title"),
                    artist = o.optString("artist"),
                    videoId = o.optString("video_id"),
                    stationId = o.optString("station_id"),
                    icyTitle = o.optString("icy_title"),
                    source = o.optString("source"),
                    playedAt = o.optLong("played_at", 0L)
                )
            )
        }
        return ApiResult(true, list, httpCode = r.httpCode)
    }

    suspend fun clearHistory(d: ClovaDevice) =
        requestDevice(d, "/api/v1/history/clear", "POST", JSONObject())

    // ---------- Audio Studio & Settings ----------

    suspend fun setVolume(d: ClovaDevice, volume: Int) =
        requestDevice(d, "/api/v1/volume", "POST", JSONObject().put("volume", volume))

    suspend fun setEQPreset(d: ClovaDevice, preset: String) =
        requestDevice(d, "/api/v1/eq", "POST", JSONObject().put("preset", preset))

    suspend fun setEQCustom(d: ClovaDevice, bass: Float, mid: Float, treble: Float, enabled: Boolean = true) =
        requestDevice(
            d, "/api/v1/eq", "POST",
            JSONObject().apply {
                put("bass_db", bass.toDouble())
                put("mid_db", mid.toDouble())
                put("treble_db", treble.toDouble())
                put("enabled", enabled)
            }
        )

    suspend fun resetEQ(d: ClovaDevice) =
        requestDevice(d, "/api/v1/eq", "POST", JSONObject().put("reset", true))

    suspend fun setAudioGain(
        d: ClovaDevice,
        mediaGainDb: Float? = null,
        assistantGainDb: Float? = null,
        loudnessNorm: Boolean? = null,
        targetRmsDbfs: Float? = null,
        reset: Boolean = false
    ): ApiResult<JSONObject> {
        val body = JSONObject()
        if (reset) {
            body.put("reset", true)
        } else {
            if (mediaGainDb != null) body.put("media_gain_db", mediaGainDb.toDouble())
            if (assistantGainDb != null) body.put("assistant_gain_db", assistantGainDb.toDouble())
            if (loudnessNorm != null) body.put("loudness_norm", loudnessNorm)
            if (targetRmsDbfs != null) body.put("target_rms_dbfs", targetRmsDbfs.toDouble())
        }
        return requestDevice(d, "/api/v1/audio/gain", "POST", body)
    }

    suspend fun setBluetooth(d: ClovaDevice, enabled: Boolean, announce: Boolean = true) =
        requestDevice(
            d, "/api/v1/bt", "POST",
            JSONObject().put("enabled", enabled).put("announce", announce)
        )

    private fun parseMediaItems(arr: JSONArray?): List<MediaItem> {
        if (arr == null) return emptyList()
        val list = mutableListOf<MediaItem>()
        for (i in 0 until arr.length()) {
            val o = arr.getJSONObject(i)
            list.add(parseMediaItem(o))
        }
        return list
    }

    private fun parseMediaItem(o: JSONObject): MediaItem = MediaItem(
        id = o.optString("id"),
        kind = o.optString("kind"),
        title = o.optString("title"),
        artist = o.optString("artist"),
        videoId = o.optString("video_id"),
        stationId = o.optString("station_id"),
        durationSec = o.optLong("duration_sec", 0L)
    )

    private fun parseQueue(o: JSONObject): QueueState = QueueState(
        active = o.optBoolean("active", false),
        source = o.optString("source", ""),
        position = o.optInt("position", 0),
        index = o.optInt("index", -1),
        total = o.optInt("total", 0),
        shuffle = o.optBoolean("shuffle", false),
        repeat = o.optString("repeat", "off"),
        hasNext = o.optBoolean("has_next", false),
        hasPrev = o.optBoolean("has_prev", false),
        current = o.optJSONObject("current")?.let { parseMediaItem(it) },
        upNext = o.optJSONObject("up_next")?.let { parseMediaItem(it) },
        items = parseMediaItems(o.optJSONArray("items"))
    )

    // ---------- v1.5.0 Weather Intelligence ----------

    private fun parseLocation(o: JSONObject?): WeatherLocationInfo {
        if (o == null) return WeatherLocationInfo()
        return WeatherLocationInfo(
            name = o.optString("name", "Jakarta"),
            admin1 = o.optString("admin1", ""),
            country = o.optString("country", ""),
            latitude = o.optDouble("latitude", -6.2088),
            longitude = o.optDouble("longitude", 106.8456),
            timezone = o.optString("timezone", "Asia/Jakarta")
        )
    }

    suspend fun fetchWeather(d: ClovaDevice, location: String = "", days: Int = 5): ApiResult<WeatherReportInfo> {
        val q = buildString {
            append("/api/v1/weather?scope=all&days=$days")
            if (location.isNotBlank()) append("&location=").append(URLEncoder.encode(location.trim(), "UTF-8"))
        }
        val r = requestDevice(d, q, timeoutMs = 12000)
        if (!r.ok || r.data == null) return ApiResult(false, error = r.error, httpCode = r.httpCode)
        val o = r.data
        val cur = o.optJSONObject("current") ?: JSONObject()
        val hArr = o.optJSONArray("hourly") ?: JSONArray()
        val hourly = mutableListOf<HourlyWeatherPoint>()
        for (i in 0 until hArr.length()) {
            val h = hArr.getJSONObject(i)
            hourly.add(
                HourlyWeatherPoint(
                    time = h.optString("time"),
                    temperatureC = h.optDouble("temperature_c", 0.0),
                    rainProbPct = h.optInt("rain_prob_pct", 0),
                    condition = h.optString("condition")
                )
            )
        }
        val dArr = o.optJSONArray("daily") ?: JSONArray()
        val daily = mutableListOf<DailyWeatherPoint>()
        for (i in 0 until dArr.length()) {
            val dp = dArr.getJSONObject(i)
            daily.add(
                DailyWeatherPoint(
                    date = dp.optString("date"),
                    tempMinC = dp.optDouble("temp_min_c", 0.0),
                    tempMaxC = dp.optDouble("temp_max_c", 0.0),
                    rainProbPct = dp.optInt("rain_prob_pct", 0),
                    condition = dp.optString("condition"),
                    sunrise = dp.optString("sunrise"),
                    sunset = dp.optString("sunset")
                )
            )
        }
        return ApiResult(
            ok = true,
            data = WeatherReportInfo(
                provider = o.optString("provider", "open-meteo"),
                cached = o.optBoolean("cached", false),
                stale = o.optBoolean("stale", false),
                location = parseLocation(o.optJSONObject("location")),
                current = CurrentWeatherInfo(
                    time = cur.optString("time"),
                    temperatureC = cur.optDouble("temperature_c", 0.0),
                    feelsLikeC = cur.optDouble("feels_like_c", 0.0),
                    humidityPct = cur.optInt("humidity_pct", 0),
                    windKmh = cur.optDouble("wind_kmh", 0.0),
                    precipitationMm = cur.optDouble("precipitation_mm", 0.0),
                    condition = cur.optString("condition")
                ),
                hourly = hourly,
                daily = daily,
                summaryId = o.optString("summary_id")
            ),
            httpCode = r.httpCode
        )
    }

    suspend fun geocodeLocation(d: ClovaDevice, query: String): ApiResult<List<WeatherLocationInfo>> {
        val enc = URLEncoder.encode(query.trim(), "UTF-8")
        val r = requestDevice(d, "/api/v1/weather/geocode?q=$enc", timeoutMs = 10000)
        if (!r.ok || r.data == null) return ApiResult(false, error = r.error, httpCode = r.httpCode)
        val arr = r.data.optJSONArray("results") ?: JSONArray()
        val out = mutableListOf<WeatherLocationInfo>()
        for (i in 0 until arr.length()) out.add(parseLocation(arr.getJSONObject(i)))
        return ApiResult(true, data = out, httpCode = r.httpCode)
    }

    suspend fun setDefaultLocation(d: ClovaDevice, loc: WeatherLocationInfo): ApiResult<WeatherLocationInfo> {
        val body = JSONObject().apply {
            put("name", loc.name)
            put("admin1", loc.admin1)
            put("country", loc.country)
            put("latitude", loc.latitude)
            put("longitude", loc.longitude)
            put("timezone", loc.timezone)
        }
        val r = requestDevice(d, "/api/v1/weather/location", "POST", body, timeoutMs = 10000)
        if (!r.ok || r.data == null) return ApiResult(false, error = r.error, httpCode = r.httpCode)
        return ApiResult(true, data = parseLocation(r.data.optJSONObject("location")), httpCode = r.httpCode)
    }

    // ---------- v1.5.0 Local Scheduler (Alarm, Timer, Reminder) ----------

    suspend fun fetchAlarms(d: ClovaDevice): ApiResult<SchedulerListState> {
        val r = requestDevice(d, "/api/v1/alarms", timeoutMs = 4000)
        if (!r.ok || r.data == null) return ApiResult(false, error = r.error, httpCode = r.httpCode)
        val o = r.data
        val arr = o.optJSONArray("items") ?: JSONArray()
        val items = mutableListOf<ScheduleItemInfo>()
        for (i in 0 until arr.length()) {
            val it = arr.getJSONObject(i)
            val dArr = it.optJSONArray("days")
            val days = mutableListOf<Int>()
            if (dArr != null) {
                for (j in 0 until dArr.length()) days.add(dArr.optInt(j))
            }
            items.add(
                ScheduleItemInfo(
                    id = it.optString("id"),
                    kind = it.optString("kind", "alarm"),
                    label = it.optString("label"),
                    message = it.optString("message"),
                    enabled = it.optBoolean("enabled", true),
                    repeat = it.optString("repeat", "once"),
                    time = it.optString("time", "00:00"),
                    days = days,
                    durationSec = it.optInt("duration_sec", 0),
                    remainingSec = it.optLong("remaining_sec", 0L)
                )
            )
        }
        val ringObj = o.optJSONObject("ringing")
        val ringing = ringObj?.let {
            RingingEventInfo(
                id = it.optString("id"),
                kind = it.optString("kind"),
                label = it.optString("label"),
                message = it.optString("message")
            )
        }
        return ApiResult(
            ok = true,
            data = SchedulerListState(
                clockValid = o.optBoolean("clock_valid", true),
                localTime = o.optString("local_time"),
                items = items,
                ringing = ringing,
                alarmVolume = o.optInt("alarm_volume", 80),
                firedCount = o.optInt("fired_count", 0),
                missedCount = o.optInt("missed_count", 0)
            ),
            httpCode = r.httpCode
        )
    }

    suspend fun addScheduleItem(
        d: ClovaDevice,
        kind: String,
        label: String,
        message: String = "",
        time: String = "",
        repeat: String = "once",
        days: List<Int> = emptyList(),
        durationSec: Int = 0
    ): ApiResult<JSONObject> {
        val body = JSONObject().apply {
            put("kind", kind)
            if (label.isNotBlank()) put("label", label)
            if (message.isNotBlank()) put("message", message)
            if (time.isNotBlank()) put("time", time)
            if (repeat.isNotBlank()) put("repeat", repeat)
            if (days.isNotEmpty()) put("days", JSONArray(days))
            if (durationSec > 0) put("duration_sec", durationSec)
        }
        return requestDevice(d, "/api/v1/alarms", "POST", body)
    }

    suspend fun toggleScheduleItem(d: ClovaDevice, id: String, enabled: Boolean): ApiResult<JSONObject> =
        requestDevice(d, "/api/v1/alarms/update", "POST", JSONObject().put("id", id).put("enabled", enabled))

    suspend fun deleteScheduleItem(d: ClovaDevice, id: String): ApiResult<JSONObject> =
        requestDevice(d, "/api/v1/alarms/delete", "POST", JSONObject().put("id", id))

    suspend fun dismissAlarm(d: ClovaDevice): ApiResult<JSONObject> =
        requestDevice(d, "/api/v1/alarms/dismiss", "POST", JSONObject())

    suspend fun snoozeAlarm(d: ClovaDevice, minutes: Int = 5): ApiResult<JSONObject> =
        requestDevice(d, "/api/v1/alarms/snooze", "POST", JSONObject().put("minutes", minutes))

    suspend fun setAlarmVolume(d: ClovaDevice, volume: Int): ApiResult<JSONObject> =
        requestDevice(d, "/api/v1/alarms/volume", "POST", JSONObject().put("volume", volume))

    suspend fun testAlarm(d: ClovaDevice, kind: String = "alarm"): ApiResult<JSONObject> =
        requestDevice(d, "/api/v1/alarms/test", "POST", JSONObject().put("kind", kind))

    // ---------- v1.5.0 Al-Qur'an Streaming ----------

    suspend fun fetchQuranCatalog(d: ClovaDevice, query: String = ""): ApiResult<List<SurahCatalogItem>> {
        val path = if (query.isBlank()) "/api/v1/quran/catalog" else "/api/v1/quran/catalog?q=${URLEncoder.encode(query.trim(), "UTF-8")}"
        val r = requestDevice(d, path, timeoutMs = 5000)
        if (!r.ok || r.data == null) return ApiResult(false, error = r.error, httpCode = r.httpCode)
        val arr = r.data.optJSONArray("surahs") ?: JSONArray()
        val list = mutableListOf<SurahCatalogItem>()
        for (i in 0 until arr.length()) {
            val s = arr.getJSONObject(i)
            list.add(
                SurahCatalogItem(
                    number = s.optInt("number"),
                    name = s.optString("name"),
                    arabic = s.optString("arabic"),
                    meaningId = s.optString("meaning_id"),
                    ayahs = s.optInt("ayahs"),
                    revelation = s.optString("revelation")
                )
            )
        }
        return ApiResult(true, data = list, httpCode = r.httpCode)
    }

    suspend fun fetchQuranQaris(d: ClovaDevice): ApiResult<Pair<List<QariItem>, QariItem>> {
        val r = requestDevice(d, "/api/v1/quran/qaris", timeoutMs = 4000)
        if (!r.ok || r.data == null) return ApiResult(false, error = r.error, httpCode = r.httpCode)
        val arr = r.data.optJSONArray("qaris") ?: JSONArray()
        val list = mutableListOf<QariItem>()
        for (i in 0 until arr.length()) {
            val q = arr.getJSONObject(i)
            list.add(QariItem(q.optString("id"), q.optString("name"), q.optString("style"), q.optString("source")))
        }
        val curObj = r.data.optJSONObject("current")
        val cur = curObj?.let { QariItem(it.optString("id"), it.optString("name"), it.optString("style"), it.optString("source")) }
            ?: list.firstOrNull() ?: QariItem("alafasy", "Mishary Rashid Alafasy")
        return ApiResult(true, data = list to cur, httpCode = r.httpCode)
    }

    suspend fun fetchQuranRadios(d: ClovaDevice): ApiResult<List<QuranRadioItem>> {
        val r = requestDevice(d, "/api/v1/quran/radios", timeoutMs = 4000)
        if (!r.ok || r.data == null) return ApiResult(false, error = r.error, httpCode = r.httpCode)
        val arr = r.data.optJSONArray("radios") ?: JSONArray()
        val list = mutableListOf<QuranRadioItem>()
        for (i in 0 until arr.length()) {
            val s = arr.getJSONObject(i)
            list.add(
                QuranRadioItem(
                    id = s.optString("id"),
                    name = s.optString("name"),
                    reciter = s.optString("reciter"),
                    style = s.optString("style", "24 Jam Live"),
                    url = s.optString("url"),
                    source = s.optString("source", "MP3Quran.net")
                )
            )
        }
        return ApiResult(true, data = list, httpCode = r.httpCode)
    }

    suspend fun playQuranRadio(d: ClovaDevice, station: String = ""): ApiResult<JSONObject> =
        requestDevice(d, "/api/v1/quran/radio/play", "POST", JSONObject().put("station", station), timeoutMs = 15000)

    suspend fun fetchQuranStatus(d: ClovaDevice): ApiResult<QuranStatusInfo> {
        val r = requestDevice(d, "/api/v1/quran/status", timeoutMs = 4000)
        if (!r.ok || r.data == null) return ApiResult(false, error = r.error, httpCode = r.httpCode)
        val q = r.data.optJSONObject("quran") ?: JSONObject()
        val su = q.optJSONObject("surah") ?: q.optJSONObject("current_surah")
        val qi = q.optJSONObject("qari")
        val rad = q.optJSONObject("current_radio")?.let {
            QuranRadioItem(
                id = it.optString("id"),
                name = it.optString("name"),
                reciter = it.optString("reciter"),
                style = it.optString("style", "24 Jam Live"),
                url = it.optString("url"),
                source = it.optString("source", "MP3Quran.net")
            )
        }
        return ApiResult(
            ok = true,
            data = QuranStatusInfo(
                active = q.optBoolean("active", false),
                mode = q.optString("mode", "surah"),
                currentSurahNumber = su?.optInt("number", 0) ?: q.optInt("current_surah", 0),
                currentSurahName = su?.optString("name", "") ?: "",
                currentRadio = rad,
                qari = qi?.let { QariItem(it.optString("id"), it.optString("name"), it.optString("style")) }
                    ?: QariItem("alafasy", "Mishary Rashid Alafasy")
            ),
            httpCode = r.httpCode
        )
    }

    suspend fun playQuranSurah(d: ClovaDevice, surah: String, qari: String = ""): ApiResult<JSONObject> {
        val body = JSONObject().put("surah", surah)
        if (qari.isNotBlank()) body.put("qari", qari)
        return requestDevice(d, "/api/v1/quran/play", "POST", body, timeoutMs = 15000)
    }

    suspend fun setQuranQari(d: ClovaDevice, qariId: String): ApiResult<JSONObject> =
        requestDevice(d, "/api/v1/quran/qari", "POST", JSONObject().put("qari", qariId))

    suspend fun quranNext(d: ClovaDevice): ApiResult<JSONObject> =
        requestDevice(d, "/api/v1/quran/next", "POST", JSONObject(), timeoutMs = 15000)

    suspend fun quranPrev(d: ClovaDevice): ApiResult<JSONObject> =
        requestDevice(d, "/api/v1/quran/previous", "POST", JSONObject(), timeoutMs = 15000)

    // ---------- v1.5.0 Prayer Times & Auto-Azan ----------

    suspend fun fetchPrayerTimes(d: ClovaDevice): ApiResult<Pair<PrayerTimesInfo, List<PrayerMethodInfo>>> {
        val r = requestDevice(d, "/api/v1/prayer/times", timeoutMs = 4000)
        if (!r.ok || r.data == null) return ApiResult(false, error = r.error, httpCode = r.httpCode)
        val p = r.data.optJSONObject("prayer") ?: JSONObject()
        val azObj = p.optJSONObject("azan_enabled") ?: JSONObject()
        val azMap = linkedMapOf(
            "subuh" to azObj.optBoolean("subuh", false),
            "dzuhur" to azObj.optBoolean("dzuhur", false),
            "ashar" to azObj.optBoolean("ashar", false),
            "maghrib" to azObj.optBoolean("maghrib", false),
            "isya" to azObj.optBoolean("isya", false)
        )
        val info = PrayerTimesInfo(
            date = p.optString("date"),
            location = parseLocation(p.optJSONObject("location")),
            method = p.optString("method", "kemenag"),
            methodName = p.optString("method_name", "Kemenag RI (SIHAT)"),
            timezone = p.optString("timezone", "Asia/Jakarta"),
            imsak = p.optString("imsak", "--:--"),
            subuh = p.optString("subuh", "--:--"),
            terbit = p.optString("terbit", "--:--"),
            dzuhur = p.optString("dzuhur", "--:--"),
            ashar = p.optString("ashar", "--:--"),
            maghrib = p.optString("maghrib", "--:--"),
            isya = p.optString("isya", "--:--"),
            nextPrayer = p.optString("next_prayer", ""),
            nextTime = p.optString("next_time", ""),
            azanEnabled = azMap,
            azanVolume = p.optInt("azan_volume", 75)
        )
        val methodsObj = r.data.optJSONObject("methods")
        val methods = mutableListOf<PrayerMethodInfo>()
        if (methodsObj != null) {
            val keys = methodsObj.keys()
            while (keys.hasNext()) {
                val k = keys.next()
                val m = methodsObj.optJSONObject(k)
                if (m != null) methods.add(PrayerMethodInfo(m.optString("id", k), m.optString("name", k)))
            }
        }
        return ApiResult(true, data = info to methods.sortedBy { if (it.id == "kemenag") "0" else if (it.id == "muhammadiyah") "1" else it.name }, httpCode = r.httpCode)
    }

    suspend fun updatePrayerConfig(
        d: ClovaDevice,
        method: String? = null,
        azanEnabled: Map<String, Boolean>? = null,
        azanVolume: Int? = null
    ): ApiResult<JSONObject> {
        val body = JSONObject()
        if (!method.isNullOrBlank()) body.put("method", method)
        if (azanEnabled != null) {
            val az = JSONObject()
            for ((k, v) in azanEnabled) az.put(k, v)
            body.put("azan_enabled", az)
        }
        if (azanVolume != null) body.put("azan_volume", azanVolume)
        return requestDevice(d, "/api/v1/prayer/config", "POST", body)
    }

    suspend fun testAzan(d: ClovaDevice): ApiResult<JSONObject> =
        requestDevice(d, "/api/v1/prayer/test_azan", "POST", JSONObject())
}
