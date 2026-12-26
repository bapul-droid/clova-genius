package com.clovagenius.app.ui

import android.content.Context
import android.os.Build
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import com.clovagenius.app.data.DeviceStore
import com.clovagenius.app.model.*
import com.clovagenius.app.network.ClovaApiClient
import com.clovagenius.app.network.ClovaDiscovery
import kotlinx.coroutines.*

/**
 * Pure JVM-testable helpers for v1.5.1 device rename, history dedup, and queue reorder.
 */
object ClovaLogicHelpers {
    fun renameDeviceInList(devices: List<ClovaDevice>, deviceId: String, newName: String): List<ClovaDevice> {
        val clean = newName.trim()
        if (deviceId.isBlank() || clean.isBlank()) return devices
        return devices.map { if (it.id == deviceId) it.copy(name = clean) else it }
    }

    fun historyKey(item: HistoryItem): String {
        val id = item.id.trim().lowercase()
        if (id.isNotEmpty()) return id
        val vid = item.videoId.trim().lowercase()
        if (vid.isNotEmpty()) return "yt:$vid"
        val sid = item.stationId.trim().lowercase()
        if (sid.isNotEmpty()) return "radio:$sid"
        return "${item.kind.trim().lowercase()}|${item.title.trim().lowercase()}"
    }

    fun dedupAndSortHistory(items: List<HistoryItem>): List<HistoryItem> {
        val sorted = items.sortedByDescending { it.playedAt }
        val seen = HashSet<String>(sorted.size)
        val out = ArrayList<HistoryItem>(sorted.size)
        for (h in sorted) {
            val k = historyKey(h)
            if (k != "|" && seen.add(k)) {
                out.add(h)
            }
        }
        return out
    }

    fun reorderListAndActiveIndex(
        items: List<MediaItem>,
        activeIndex: Int,
        from: Int,
        to: Int
    ): Pair<List<MediaItem>, Int> {
        if (from !in items.indices || to !in items.indices || from == to) {
            return items to activeIndex
        }
        val mutable = items.toMutableList()
        val moved = mutable.removeAt(from)
        mutable.add(to, moved)
        val newActive = when {
            activeIndex !in items.indices -> activeIndex
            activeIndex == from -> to
            from < activeIndex && activeIndex <= to -> activeIndex - 1
            to <= activeIndex && activeIndex < from -> activeIndex + 1
            else -> activeIndex
        }
        return mutable to newActive
    }
}

/**
 * Local-first state controller managing multi-device Clova speakers, realtime telemetry polling,
 * media playback, playlists/favorites/history, Audio Studio, and Device Settings.
 */
class ClovaController(
    private val context: Context,
    private val scope: CoroutineScope
) {
    private val store = DeviceStore(context)

    var themeMode by mutableStateOf(store.loadThemeMode())
        private set
    var devices by mutableStateOf(store.loadDevices())
        private set
    var activeDeviceId by mutableStateOf(store.loadActiveDeviceId())
        private set
    var deviceOnlineMap by mutableStateOf<Map<String, Boolean>>(emptyMap())
        private set

    var discovered by mutableStateOf<List<DiscoveredClova>>(emptyList())
        private set
    var isScanning by mutableStateOf(false)
        private set

    var status by mutableStateOf(ClovaStatus())
        private set
    var radioStations by mutableStateOf<List<RadioStation>>(emptyList())
        private set
    var playlists by mutableStateOf<List<LocalPlaylist>>(emptyList())
        private set
    var favorites by mutableStateOf<List<MediaItem>>(emptyList())
        private set
    var history by mutableStateOf<List<HistoryItem>>(emptyList())
        private set
    var ytSearchResults by mutableStateOf<List<YouTubeSearchItem>>(emptyList())
        private set
    var isSearchingYT by mutableStateOf(false)
        private set
    var isBusy by mutableStateOf(false)
        private set
    var message by mutableStateOf<String?>(null)
        private set

    // ---------- v1.5.0 Standalone Services State ----------
    var weatherReport by mutableStateOf<WeatherReportInfo?>(null)
        private set
    var geocodeResults by mutableStateOf<List<WeatherLocationInfo>>(emptyList())
        private set
    var isLoadingWeather by mutableStateOf(false)
        private set

    var schedulerState by mutableStateOf(SchedulerListState())
        private set

    var quranCatalog by mutableStateOf<List<SurahCatalogItem>>(emptyList())
        private set
    var quranQaris by mutableStateOf<List<QariItem>>(emptyList())
        private set
    var quranRadios by mutableStateOf<List<QuranRadioItem>>(emptyList())
        private set
    var quranStatus by mutableStateOf(QuranStatusInfo())
        private set

    var prayerTimes by mutableStateOf<PrayerTimesInfo?>(null)
        private set
    var prayerMethods by mutableStateOf<List<PrayerMethodInfo>>(emptyList())
        private set

    private var pollJob: Job? = null
    private var studioDebounceJob: Job? = null
    private var deviceSwitchGen: Long = 0L

    val activeDevice: ClovaDevice?
        get() = devices.firstOrNull { it.id == activeDeviceId } ?: devices.firstOrNull()

    private fun isActiveGeneration(dev: ClovaDevice, gen: Long): Boolean =
        gen == deviceSwitchGen && activeDevice?.id == dev.id

    init {
        if (activeDeviceId.isBlank() && devices.isNotEmpty()) {
            activeDeviceId = devices.first().id
            store.saveActiveDeviceId(activeDeviceId)
        }
        startPolling()
    }

    fun clearMessage() { message = null }
    private fun notify(msg: String) { message = msg }

    fun setTheme(mode: AppThemeMode) {
        themeMode = mode
        store.saveThemeMode(mode)
    }

    fun startPolling() {
        pollJob?.cancel()
        pollJob = scope.launch {
            var tick = 0
            while (isActive) {
                val dev = activeDevice
                val gen = deviceSwitchGen
                if (dev != null && dev.isPaired) {
                    val res = ClovaApiClient.fetchStatus(dev)
                    if (!isActiveGeneration(dev, gen)) {
                        delay(150)
                        continue
                    }
                    if (res.ok && res.data != null) {
                        status = res.data
                        deviceOnlineMap = deviceOnlineMap + (dev.id to true)
                        if (tick % 4 == 0 || radioStations.isEmpty()) {
                            refreshLibrarySilently(dev, gen)
                        }
                    } else {
                        status = status.copy(online = false, authError = res.httpCode == 401, state = if (res.httpCode == 401) "AUTH_REQUIRED" else "OFFLINE")
                        deviceOnlineMap = deviceOnlineMap + (dev.id to false)
                    }
                }
                if (tick % 5 == 0 && devices.size > 1) {
                    for (other in devices) {
                        if (other.id == dev?.id) continue
                        val probe = ClovaApiClient.probeDiscoveryInfo(other.host, other.port, other.tlsSha256)
                        deviceOnlineMap = deviceOnlineMap + (other.id to probe.ok)
                    }
                }
                tick++
                delay(2500)
            }
        }
    }

    private suspend fun refreshLibrarySilently(dev: ClovaDevice, gen: Long = deviceSwitchGen) {
        if (!isActiveGeneration(dev, gen)) return
        if (radioStations.isEmpty()) {
            ClovaApiClient.fetchRadioStations(dev).data?.let {
                if (isActiveGeneration(dev, gen)) radioStations = it
            }
        }
        ClovaApiClient.fetchPlaylists(dev).data?.let {
            if (isActiveGeneration(dev, gen)) playlists = it
        }
        ClovaApiClient.fetchFavorites(dev).data?.let {
            if (isActiveGeneration(dev, gen)) favorites = it
        }
        ClovaApiClient.fetchHistory(dev).data?.let {
            if (isActiveGeneration(dev, gen)) history = ClovaLogicHelpers.dedupAndSortHistory(it)
        }
    }

    fun refreshNow() {
        val dev = activeDevice ?: return
        val gen = deviceSwitchGen
        scope.launch {
            val res = ClovaApiClient.fetchStatus(dev)
            if (!isActiveGeneration(dev, gen)) return@launch
            if (res.ok && res.data != null) {
                status = res.data
                deviceOnlineMap = deviceOnlineMap + (dev.id to true)
                refreshLibrarySilently(dev, gen)
            } else {
                status = status.copy(online = false, authError = res.httpCode == 401)
                deviceOnlineMap = deviceOnlineMap + (dev.id to false)
            }
        }
    }

    // ---------- 1. Device Manager ----------

    fun scanLanDevices() {
        if (isScanning) return
        scope.launch {
            isScanning = true
            val found = ClovaDiscovery.scanLan(context)
            discovered = found
            isScanning = false
            notify(if (found.isEmpty()) "Tidak ada Clova terdeteksi via UDP; gunakan Tambah Manual IP" else "Ditemukan ${found.size} perangkat Clova di LAN")
        }
    }

    fun probeManualHost(host: String, port: Int = 18443, onFound: (DiscoveredClova) -> Unit) {
        val cleanHost = host.trim()
        if (cleanHost.isBlank()) {
            notify("Masukkan alamat IP Clova")
            return
        }
        scope.launch {
            isBusy = true
            // Strict HTTPS-only: NEVER auto-downgrade to plaintext HTTP!
            val r = ClovaApiClient.probeDiscoveryInfo(cleanHost, port)
            isBusy = false
            if (r.ok && r.data != null) {
                if (discovered.none { it.deviceId == r.data.deviceId }) {
                    discovered = listOf(r.data) + discovered
                }
                onFound(r.data)
            } else {
                notify("Gagal menghubungi HTTPS $cleanHost:$port (${r.error})")
            }
        }
    }

    fun pairWithPhysicalButton(target: DiscoveredClova, customName: String = "", onDone: () -> Unit = {}) {
        scope.launch {
            isBusy = true
            val clientName = "${Build.MANUFACTURER} ${Build.MODEL}".trim().ifBlank { "Android App" }
            val r = ClovaApiClient.pairDevicePhysical(target.host, target.port, target.tlsSha256, clientName)
            isBusy = false
            if (r.ok && r.data != null) {
                val paired = if (customName.isNotBlank()) r.data.copy(name = customName.trim()) else r.data
                upsertDevice(paired, select = true)
                notify("Pairing tombol fisik berhasil: ${paired.name}")
                onDone()
            } else {
                notify("Pairing gagal: ${r.error}")
            }
        }
    }

    fun pairWithPin(target: DiscoveredClova, pin: String, customName: String = "", onDone: () -> Unit = {}) {
        scope.launch {
            isBusy = true
            val clientName = "${Build.MANUFACTURER} ${Build.MODEL}".trim().ifBlank { "Android App" }
            val r = ClovaApiClient.pairDevice(target.host, target.port, target.tlsSha256, pin.trim(), clientName)
            isBusy = false
            if (r.ok && r.data != null) {
                val paired = if (customName.isNotBlank()) r.data.copy(name = customName.trim()) else r.data
                upsertDevice(paired, select = true)
                notify("Pairing TLS Pinned berhasil: ${paired.name}")
                onDone()
            } else {
                notify("Pairing gagal: ${r.error}")
            }
        }
    }

    fun addWithDirectToken(target: DiscoveredClova, token: String, customName: String = "", onDone: () -> Unit = {}) {
        scope.launch {
            isBusy = true
            val probe = ClovaApiClient.probeDiscoveryInfo(target.host, target.port, target.tlsSha256)
            if (!probe.ok || probe.data == null) {
                isBusy = false
                notify("Verifikasi TLS gagal: ${probe.error}")
                return@launch
            }
            val tempDev = ClovaDevice(
                id = probe.data.deviceId,
                name = customName.trim().ifBlank { probe.data.name },
                host = target.host,
                port = target.port,
                useTls = true,
                tlsSha256 = probe.data.tlsSha256,
                token = token.trim(),
                firmware = probe.data.version
            )
            val verify = ClovaApiClient.verifyToken(tempDev)
            isBusy = false
            if (verify.ok) {
                upsertDevice(tempDev, select = true)
                notify("Token TLS Pinned terverifikasi: ${tempDev.name}")
                onDone()
            } else {
                notify("Token ditolak (${verify.error})")
            }
        }
    }

    private fun upsertDevice(dev: ClovaDevice, select: Boolean) {
        val existing = devices.firstOrNull { it.id == dev.id }
        val finalDev = if (existing != null && existing.name.isNotBlank() && (dev.name.isBlank() || dev.name == "Clova ON+")) {
            dev.copy(name = existing.name)
        } else {
            dev
        }
        val next = devices.filterNot { it.id == finalDev.id || (it.host == finalDev.host && it.port == finalDev.port) } + finalDev
        devices = next
        store.saveDevices(next)
        if (select) {
            selectDevice(finalDev.id)
        }
    }

    fun renameDevice(deviceId: String, newName: String) {
        val clean = newName.trim()
        if (clean.isBlank()) {
            notify("Nama perangkat tidak boleh kosong")
            return
        }
        val next = ClovaLogicHelpers.renameDeviceInList(devices, deviceId, clean)
        devices = next
        store.saveDevices(next)
        notify("Nama lokal diperbarui: $clean")
    }

    fun selectDevice(deviceId: String) {
        if (deviceId == activeDeviceId && status.online) {
            refreshNow()
            return
        }
        deviceSwitchGen++
        studioDebounceJob?.cancel()
        activeDeviceId = deviceId
        store.saveActiveDeviceId(deviceId)
        // Strict per-device state isolation: clear ALL device-scoped slices immediately
        status = ClovaStatus()
        radioStations = emptyList()
        playlists = emptyList()
        favorites = emptyList()
        history = emptyList()
        ytSearchResults = emptyList()
        weatherReport = null
        geocodeResults = emptyList()
        schedulerState = SchedulerListState()
        quranCatalog = emptyList()
        quranQaris = emptyList()
        quranRadios = emptyList()
        quranStatus = QuranStatusInfo()
        prayerTimes = null
        prayerMethods = emptyList()
        startPolling()
        refreshNow()
    }

    fun removeDevice(dev: ClovaDevice, revokeRemote: Boolean = true) {
        scope.launch {
            if (revokeRemote && dev.isPaired) {
                ClovaApiClient.revokeToken(dev)
            }
            val next = devices.filterNot { it.id == dev.id }
            devices = next
            store.saveDevices(next)
            if (activeDeviceId == dev.id) {
                activeDeviceId = next.firstOrNull()?.id ?: ""
                store.saveActiveDeviceId(activeDeviceId)
                status = ClovaStatus()
            }
            notify("Perangkat ${dev.name} dihapus")
        }
    }

    // ---------- 2. Now Playing & Queue ----------

    fun togglePlayPause() {
        val dev = activeDevice ?: return
        scope.launch {
            val st = status.nowPlaying.state
            val r = if (st == "playing" || st == "ducked") ClovaApiClient.mediaPause(dev) else ClovaApiClient.mediaResume(dev)
            if (!r.ok) notify(r.error)
            refreshNow()
        }
    }

    fun stopMedia() {
        val dev = activeDevice ?: return
        scope.launch {
            ClovaApiClient.mediaStop(dev)
            refreshNow()
        }
    }

    fun nextTrack() {
        val dev = activeDevice ?: return
        scope.launch {
            isBusy = true
            val r = ClovaApiClient.queueNext(dev)
            isBusy = false
            if (!r.ok) notify(r.error)
            refreshNow()
        }
    }

    fun prevTrack() {
        val dev = activeDevice ?: return
        scope.launch {
            isBusy = true
            val r = ClovaApiClient.queuePrev(dev)
            isBusy = false
            if (!r.ok) notify(r.error)
            refreshNow()
        }
    }

    fun jumpQueue(index: Int) {
        val dev = activeDevice ?: return
        scope.launch {
            isBusy = true
            val r = ClovaApiClient.queueJump(dev, index)
            isBusy = false
            if (!r.ok) notify(r.error)
            refreshNow()
        }
    }

    fun removeQueueIndex(index: Int) {
        val dev = activeDevice ?: return
        scope.launch {
            ClovaApiClient.queueRemove(dev, index)
            refreshNow()
        }
    }

    fun reorderQueue(from: Int, to: Int) {
        val dev = activeDevice ?: return
        val gen = deviceSwitchGen
        val curQ = status.queue
        if (from !in curQ.items.indices || to !in curQ.items.indices || from == to) return
        val (reordered, newIdx) = ClovaLogicHelpers.reorderListAndActiveIndex(curQ.items, curQ.index, from, to)
        status = status.copy(
            queue = curQ.copy(
                items = reordered,
                index = newIdx,
                position = if (newIdx >= 0) newIdx + 1 else curQ.position
            )
        )
        scope.launch {
            val r = ClovaApiClient.queueReorder(dev, from, to)
            if (!isActiveGeneration(dev, gen)) return@launch
            if (!r.ok) {
                notify("Gagal ubah urutan antrean: ${r.error}")
            }
            refreshNow()
        }
    }

    fun clearQueue() {
        val dev = activeDevice ?: return
        scope.launch {
            ClovaApiClient.queueClear(dev)
            refreshNow()
        }
    }

    fun toggleShuffle() {
        val dev = activeDevice ?: return
        val next = !status.queue.shuffle
        scope.launch {
            ClovaApiClient.queueSetMode(dev, shuffle = next)
            refreshNow()
        }
    }

    fun cycleRepeat() {
        val dev = activeDevice ?: return
        val next = when (status.queue.repeat) {
            "off" -> "all"
            "all" -> "one"
            else -> "off"
        }
        scope.launch {
            ClovaApiClient.queueSetMode(dev, repeat = next)
            refreshNow()
        }
    }

    fun toggleCurrentFavorite() {
        val dev = activeDevice ?: return
        scope.launch {
            val r = if (status.nowPlaying.isFavorite) {
                ClovaApiClient.removeCurrentFavorite(dev)
            } else {
                ClovaApiClient.addCurrentFavorite(dev)
            }
            if (r.ok) notify(if (status.nowPlaying.isFavorite) "Dihapus dari favorit" else "Disimpan ke favorit")
            else notify(r.error)
            refreshNow()
        }
    }

    // ---------- 3. Media Library ----------

    fun searchYouTube(query: String) {
        val dev = activeDevice ?: return
        if (query.isBlank()) return
        scope.launch {
            isSearchingYT = true
            val r = ClovaApiClient.searchYouTube(dev, query, 8)
            isSearchingYT = false
            if (r.ok && r.data != null) {
                ytSearchResults = r.data
            } else {
                notify("Pencarian gagal: ${r.error}")
            }
        }
    }

    fun playYouTubeItem(item: YouTubeSearchItem) {
        val dev = activeDevice ?: return
        scope.launch {
            isBusy = true
            val r = ClovaApiClient.playYouTube(dev, videoId = item.videoId)
            isBusy = false
            if (r.ok) notify("Memutar: ${item.title}") else notify(r.error)
            refreshNow()
        }
    }

    fun enqueueYouTubeItem(item: YouTubeSearchItem, playNext: Boolean = false) {
        val dev = activeDevice ?: return
        scope.launch {
            val r = ClovaApiClient.queueAddYouTube(dev, item, playNext)
            if (r.ok) notify(if (playNext) "Diputar berikutnya: ${item.title}" else "Ditambahkan ke antrean")
            else notify(r.error)
            refreshNow()
        }
    }

    fun addYouTubeFavorite(item: YouTubeSearchItem) {
        val dev = activeDevice ?: return
        scope.launch {
            val r = ClovaApiClient.addYouTubeFavorite(dev, item)
            if (r.ok) notify("Disimpan ke favorit: ${item.title}") else notify(r.error)
            refreshNow()
        }
    }

    fun playRadioStation(st: RadioStation) {
        val dev = activeDevice ?: return
        scope.launch {
            isBusy = true
            val r = ClovaApiClient.playRadio(dev, st.id)
            isBusy = false
            if (r.ok) notify("Memutar radio: ${st.name}") else notify(r.error)
            refreshNow()
        }
    }

    fun addRadioFavorite(st: RadioStation) {
        val dev = activeDevice ?: return
        scope.launch {
            val r = ClovaApiClient.addRadioFavorite(dev, st.id)
            if (r.ok) notify("Radio favorit disimpan: ${st.name}") else notify(r.error)
            refreshNow()
        }
    }

    fun createPlaylist(name: String) {
        val dev = activeDevice ?: return
        if (name.isBlank()) return
        scope.launch {
            val r = ClovaApiClient.createPlaylist(dev, name.trim())
            if (r.ok) notify("Playlist '$name' dibuat") else notify(r.error)
            refreshNow()
        }
    }

    fun deletePlaylist(id: String) {
        val dev = activeDevice ?: return
        scope.launch {
            ClovaApiClient.deletePlaylist(dev, id)
            refreshNow()
        }
    }

    fun addYouTubeToPlaylist(playlistName: String, item: YouTubeSearchItem) {
        val dev = activeDevice ?: return
        scope.launch {
            val r = ClovaApiClient.addYouTubeToPlaylist(dev, playlistName, item)
            if (r.ok) notify("Ditambahkan ke '$playlistName'") else notify(r.error)
            refreshNow()
        }
    }

    fun addCurrentToPlaylist(playlistName: String) {
        val dev = activeDevice ?: return
        scope.launch {
            val r = ClovaApiClient.addCurrentToPlaylist(dev, playlistName)
            if (r.ok) notify("Media aktif ditambahkan ke '$playlistName'") else notify(r.error)
            refreshNow()
        }
    }

    fun removePlaylistItem(playlistId: String, index: Int) {
        val dev = activeDevice ?: return
        scope.launch {
            ClovaApiClient.removePlaylistItem(dev, playlistId, index)
            refreshNow()
        }
    }

    fun playPlaylist(playlistId: String, shuffle: Boolean = false) {
        val dev = activeDevice ?: return
        scope.launch {
            isBusy = true
            val r = ClovaApiClient.playPlaylist(dev, playlistId, shuffle)
            isBusy = false
            if (!r.ok) notify(r.error)
            refreshNow()
        }
    }

    fun playFavorites(kind: String = "all", shuffle: Boolean = false) {
        val dev = activeDevice ?: return
        scope.launch {
            isBusy = true
            val r = ClovaApiClient.playFavorites(dev, kind, shuffle)
            isBusy = false
            if (!r.ok) notify(r.error)
            refreshNow()
        }
    }

    fun removeFavorite(id: String) {
        val dev = activeDevice ?: return
        scope.launch {
            ClovaApiClient.removeFavorite(dev, id)
            refreshNow()
        }
    }

    fun playMediaItem(item: MediaItem) {
        val dev = activeDevice ?: return
        scope.launch {
            isBusy = true
            val r = if (item.kind == "radio") {
                ClovaApiClient.playRadio(dev, item.stationId.ifBlank { item.title })
            } else {
                ClovaApiClient.playYouTube(dev, videoId = item.videoId, query = item.title)
            }
            isBusy = false
            if (!r.ok) notify(r.error)
            refreshNow()
        }
    }

    fun playHistoryItem(item: HistoryItem) {
        playMediaItem(
            MediaItem(
                id = item.id, kind = item.kind, title = item.title,
                artist = item.artist, videoId = item.videoId, stationId = item.stationId
            )
        )
    }

    fun clearHistory() {
        val dev = activeDevice ?: return
        scope.launch {
            ClovaApiClient.clearHistory(dev)
            refreshNow()
        }
    }

    // ---------- 4. Audio Studio (Realtime, Debounced) ----------

    fun setVolumeRealtime(vol: Int) {
        val dev = activeDevice ?: return
        status = status.copy(volume = vol)
        studioDebounceJob?.cancel()
        studioDebounceJob = scope.launch {
            delay(80)
            ClovaApiClient.setVolume(dev, vol)
        }
    }

    fun setEQPresetRealtime(preset: String) {
        val dev = activeDevice ?: return
        scope.launch {
            val r = ClovaApiClient.setEQPreset(dev, preset)
            if (!r.ok) notify(r.error)
            refreshNow()
        }
    }

    fun setEQCustomRealtime(bass: Float, mid: Float, treble: Float, enabled: Boolean = true) {
        val dev = activeDevice ?: return
        status = status.copy(eq = status.eq.copy(preset = "custom", bassDb = bass, midDb = mid, trebleDb = treble, enabled = enabled))
        studioDebounceJob?.cancel()
        studioDebounceJob = scope.launch {
            delay(90)
            ClovaApiClient.setEQCustom(dev, bass, mid, treble, enabled)
        }
    }

    fun resetEQ() {
        val dev = activeDevice ?: return
        scope.launch {
            ClovaApiClient.resetEQ(dev)
            refreshNow()
        }
    }

    fun updateAudioBalanceRealtime(
        mediaGainDb: Float? = null,
        assistantGainDb: Float? = null,
        loudnessNorm: Boolean? = null,
        targetRmsDbfs: Float? = null
    ) {
        val dev = activeDevice ?: return
        status = status.copy(
            audioBalance = status.audioBalance.copy(
                mediaGainDb = mediaGainDb ?: status.audioBalance.mediaGainDb,
                assistantGainDb = assistantGainDb ?: status.audioBalance.assistantGainDb,
                loudnessNorm = loudnessNorm ?: status.audioBalance.loudnessNorm,
                targetRmsDbfs = targetRmsDbfs ?: status.audioBalance.targetRmsDbfs
            )
        )
        studioDebounceJob?.cancel()
        studioDebounceJob = scope.launch {
            delay(90)
            ClovaApiClient.setAudioGain(dev, mediaGainDb, assistantGainDb, loudnessNorm, targetRmsDbfs)
        }
    }

    fun resetAudioBalance() {
        val dev = activeDevice ?: return
        scope.launch {
            ClovaApiClient.setAudioGain(dev, reset = true)
            refreshNow()
        }
    }

    // ---------- 5. Device Settings ----------

    fun toggleBluetooth(enabled: Boolean) {
        val dev = activeDevice ?: return
        scope.launch {
            isBusy = true
            val r = ClovaApiClient.setBluetooth(dev, enabled, announce = true)
            isBusy = false
            if (r.ok) notify(if (enabled) "Mengaktifkan mode Bluetooth Speaker..." else "Kembali ke mode Xiaozhi...")
            else notify(r.error)
            delay(1500)
            refreshNow()
        }
    }

    // ---------- 6. v1.5.0 Standalone Services (Weather, Scheduler, Quran, Prayer) ----------

    fun loadWeather(location: String = "") {
        val dev = activeDevice ?: return
        val gen = deviceSwitchGen
        scope.launch {
            isLoadingWeather = true
            val r = ClovaApiClient.fetchWeather(dev, location, days = 5)
            if (!isActiveGeneration(dev, gen)) return@launch
            isLoadingWeather = false
            if (r.ok && r.data != null) weatherReport = r.data
            else notify("Gagal memuat cuaca: ${r.error}")
        }
    }

    fun searchGeocode(query: String) {
        val dev = activeDevice ?: return
        if (query.isBlank()) return
        scope.launch {
            isLoadingWeather = true
            val r = ClovaApiClient.geocodeLocation(dev, query)
            isLoadingWeather = false
            if (r.ok && r.data != null) geocodeResults = r.data
            else notify("Pencarian lokasi gagal: ${r.error}")
        }
    }

    fun saveDefaultLocation(loc: WeatherLocationInfo) {
        val dev = activeDevice ?: return
        scope.launch {
            isBusy = true
            val r = ClovaApiClient.setDefaultLocation(dev, loc)
            isBusy = false
            if (r.ok) {
                geocodeResults = emptyList()
                notify("Lokasi default diatur ke ${loc.displayLabel}")
                loadWeather()
                loadPrayer()
            } else {
                notify("Gagal menyimpan lokasi: ${r.error}")
            }
        }
    }

    fun loadAlarms() {
        val dev = activeDevice ?: return
        val gen = deviceSwitchGen
        scope.launch {
            val r = ClovaApiClient.fetchAlarms(dev)
            if (!isActiveGeneration(dev, gen)) return@launch
            if (r.ok && r.data != null) schedulerState = r.data
            else if (r.error.isNotBlank()) notify("Gagal memuat alarm: ${r.error}")
        }
    }

    fun addAlarm(label: String, time: String, repeat: String) {
        val dev = activeDevice ?: return
        scope.launch {
            isBusy = true
            val r = ClovaApiClient.addScheduleItem(dev, kind = "alarm", label = label.ifBlank { "Alarm" }, time = time, repeat = repeat)
            isBusy = false
            if (r.ok) { notify("Alarm $time ditambahkan"); loadAlarms() } else notify(r.error)
        }
    }

    fun addTimer(minutes: Int, label: String = "") {
        val dev = activeDevice ?: return
        scope.launch {
            isBusy = true
            val lbl = label.ifBlank { "Timer $minutes menit" }
            val r = ClovaApiClient.addScheduleItem(dev, kind = "timer", label = lbl, durationSec = minutes * 60)
            isBusy = false
            if (r.ok) { notify("$lbl dimulai"); loadAlarms() } else notify(r.error)
        }
    }

    fun addReminder(message: String, time: String) {
        val dev = activeDevice ?: return
        scope.launch {
            isBusy = true
            val r = ClovaApiClient.addScheduleItem(dev, kind = "reminder", label = message.take(32), message = message, time = time, repeat = "once")
            isBusy = false
            if (r.ok) { notify("Pengingat $time disimpan"); loadAlarms() } else notify(r.error)
        }
    }

    fun toggleAlarm(id: String, enabled: Boolean) {
        val dev = activeDevice ?: return
        scope.launch {
            val r = ClovaApiClient.toggleScheduleItem(dev, id, enabled)
            if (r.ok) loadAlarms() else notify(r.error)
        }
    }

    fun deleteAlarm(id: String) {
        val dev = activeDevice ?: return
        scope.launch {
            val r = ClovaApiClient.deleteScheduleItem(dev, id)
            if (r.ok) { notify("Jadwal dihapus"); loadAlarms() } else notify(r.error)
        }
    }

    fun dismissRinging() {
        val dev = activeDevice ?: return
        scope.launch {
            ClovaApiClient.dismissAlarm(dev)
            notify("Alarm dimatikan")
            loadAlarms()
        }
    }

    fun snoozeRinging(minutes: Int = 5) {
        val dev = activeDevice ?: return
        scope.launch {
            val r = ClovaApiClient.snoozeAlarm(dev, minutes)
            if (r.ok) notify("Alarm ditunda $minutes menit") else notify(r.error)
            loadAlarms()
        }
    }

    fun setAlarmVolume(volume: Int) {
        val dev = activeDevice ?: return
        val clamped = volume.coerceIn(10, 100)
        schedulerState = schedulerState.copy(alarmVolume = clamped)
        scope.launch {
            val r = ClovaApiClient.setAlarmVolume(dev, clamped)
            if (r.ok) notify("Volume alarm diatur ke $clamped%")
            else {
                notify("Gagal mengatur volume alarm: ${r.error}")
                loadAlarms()
            }
        }
    }

    fun testAlarm(kind: String = "alarm") {
        val dev = activeDevice ?: return
        scope.launch {
            val r = ClovaApiClient.testAlarm(dev, kind)
            if (r.ok) {
                notify("Memutar pratinjau suara alarm (${schedulerState.alarmVolume}%)...")
                loadAlarms()
            } else notify(r.error)
        }
    }

    fun loadQuran(query: String = "") {
        val dev = activeDevice ?: return
        val gen = deviceSwitchGen
        scope.launch {
            ClovaApiClient.fetchQuranCatalog(dev, query).data?.let {
                if (isActiveGeneration(dev, gen)) quranCatalog = it
            }
            if (quranQaris.isEmpty()) {
                ClovaApiClient.fetchQuranQaris(dev).data?.let { (list, _) ->
                    if (isActiveGeneration(dev, gen)) quranQaris = list
                }
            }
            if (quranRadios.isEmpty()) {
                ClovaApiClient.fetchQuranRadios(dev).data?.let {
                    if (isActiveGeneration(dev, gen)) quranRadios = it
                }
            }
            ClovaApiClient.fetchQuranStatus(dev).data?.let {
                if (isActiveGeneration(dev, gen)) quranStatus = it
            }
        }
    }

    fun playQuranRadio(stationIdOrName: String = "") {
        val dev = activeDevice ?: return
        val gen = deviceSwitchGen
        scope.launch {
            isBusy = true
            val r = ClovaApiClient.playQuranRadio(dev, stationIdOrName)
            isBusy = false
            if (!isActiveGeneration(dev, gen)) return@launch
            if (r.ok) {
                notify("Memutar Radio Al-Quran 24 Jam...")
                ClovaApiClient.fetchQuranStatus(dev).data?.let {
                    if (isActiveGeneration(dev, gen)) quranStatus = it
                }
                refreshNow()
            } else notify(r.error)
        }
    }

    fun playSurah(surahNumberOrName: String) {
        val dev = activeDevice ?: return
        scope.launch {
            isBusy = true
            val r = ClovaApiClient.playQuranSurah(dev, surahNumberOrName)
            isBusy = false
            if (r.ok) {
                notify("Memutar Al-Qur'an...")
                ClovaApiClient.fetchQuranStatus(dev).data?.let { quranStatus = it }
                refreshNow()
            } else notify(r.error)
        }
    }

    fun selectQari(qariId: String) {
        val dev = activeDevice ?: return
        scope.launch {
            val r = ClovaApiClient.setQuranQari(dev, qariId)
            if (r.ok) {
                notify("Qari diperbarui")
                ClovaApiClient.fetchQuranStatus(dev).data?.let { quranStatus = it }
            } else notify(r.error)
        }
    }

    fun nextSurah() {
        val dev = activeDevice ?: return
        scope.launch {
            isBusy = true
            val r = ClovaApiClient.quranNext(dev)
            isBusy = false
            if (r.ok) { ClovaApiClient.fetchQuranStatus(dev).data?.let { quranStatus = it }; refreshNow() }
            else notify(r.error)
        }
    }

    fun prevSurah() {
        val dev = activeDevice ?: return
        scope.launch {
            isBusy = true
            val r = ClovaApiClient.quranPrev(dev)
            isBusy = false
            if (r.ok) { ClovaApiClient.fetchQuranStatus(dev).data?.let { quranStatus = it }; refreshNow() }
            else notify(r.error)
        }
    }

    fun loadPrayer() {
        val dev = activeDevice ?: return
        val gen = deviceSwitchGen
        scope.launch {
            val r = ClovaApiClient.fetchPrayerTimes(dev)
            if (!isActiveGeneration(dev, gen)) return@launch
            if (r.ok && r.data != null) {
                prayerTimes = r.data.first
                if (r.data.second.isNotEmpty()) prayerMethods = r.data.second
            } else if (r.error.isNotBlank()) {
                notify("Gagal memuat jadwal shalat: ${r.error}")
            }
        }
    }

    fun setPrayerMethod(methodId: String) {
        val dev = activeDevice ?: return
        scope.launch {
            val r = ClovaApiClient.updatePrayerConfig(dev, method = methodId)
            if (r.ok) { notify("Metode jadwal shalat diperbarui"); loadPrayer() } else notify(r.error)
        }
    }

    fun toggleAzan(prayerKey: String, enabled: Boolean) {
        val dev = activeDevice ?: return
        scope.launch {
            val r = ClovaApiClient.updatePrayerConfig(dev, azanEnabled = mapOf(prayerKey to enabled))
            if (r.ok) {
                notify("Azan otomatis ${prayerKey.replaceFirstChar { it.uppercase() }} ${if (enabled) "AKTIF" else "NONAKTIF"}")
                loadPrayer()
            } else notify(r.error)
        }
    }

    fun setAzanVolume(volume: Int) {
        val dev = activeDevice ?: return
        val clamped = volume.coerceIn(10, 100)
        prayerTimes = prayerTimes?.copy(azanVolume = clamped)
        scope.launch {
            val r = ClovaApiClient.updatePrayerConfig(dev, azanVolume = clamped)
            if (r.ok) notify("Volume azan diatur ke $clamped%")
            else {
                notify("Gagal mengatur volume azan: ${r.error}")
                loadPrayer()
            }
        }
    }

    fun testAzan() {
        val dev = activeDevice ?: return
        scope.launch {
            val r = ClovaApiClient.testAzan(dev)
            if (r.ok) notify("Memutar pratinjau Azan di Clova...") else notify(r.error)
        }
    }
}
