package com.clovagenius.app.model

enum class AppThemeMode(val id: String, val label: String) {
    SYSTEM("system", "Sistem"),
    DARK("dark", "Gelap"),
    LIGHT("light", "Terang");

    companion object {
        fun fromId(id: String?): AppThemeMode =
            entries.firstOrNull { it.id == id } ?: SYSTEM
    }
}

data class ClovaDevice(
    val id: String,
    val name: String,
    val host: String,
    val port: Int = 18443,
    val useTls: Boolean = true,
    val tlsSha256: String = "",
    val token: String = "",
    val tokenId: String = "",
    val model: String = "Clova ON+",
    val firmware: String = "",
    val addedAt: Long = System.currentTimeMillis()
) {
    val baseUrl: String get() = "${if (useTls) "https" else "http"}://$host:$port"
    val isPaired: Boolean get() = token.length >= 32
}

data class DiscoveredClova(
    val deviceId: String,
    val name: String,
    val host: String,
    val port: Int,
    val model: String,
    val version: String,
    val state: String,
    val pairRequired: Boolean,
    val tls: Boolean = false,
    val tlsSha256: String = "",
    val pairWindowActive: Boolean = false,
    val pairWindowRemainingSec: Int = 0
)

data class MediaItem(
    val id: String,
    val kind: String, // "youtube" | "radio"
    val title: String,
    val artist: String = "",
    val videoId: String = "",
    val stationId: String = "",
    val durationSec: Long = 0L
)

data class LocalPlaylist(
    val id: String,
    val name: String,
    val items: List<MediaItem>,
    val updatedAt: Long = 0L
)

data class HistoryItem(
    val id: String,
    val kind: String,
    val title: String,
    val artist: String = "",
    val videoId: String = "",
    val stationId: String = "",
    val icyTitle: String = "",
    val source: String = "",
    val playedAt: Long = 0L
)

data class RadioStation(
    val id: String,
    val name: String,
    val city: String,
    val genre: String,
    val url: String
)

data class YouTubeSearchItem(
    val videoId: String,
    val title: String,
    val channel: String,
    val durationSec: Long,
    val durationText: String
)

data class QueueState(
    val active: Boolean = false,
    val source: String = "",
    val position: Int = 0,
    val index: Int = -1,
    val total: Int = 0,
    val shuffle: Boolean = false,
    val repeat: String = "off", // "off" | "one" | "all"
    val hasNext: Boolean = false,
    val hasPrev: Boolean = false,
    val current: MediaItem? = null,
    val upNext: MediaItem? = null,
    val items: List<MediaItem> = emptyList()
)

data class NowPlayingInfo(
    val state: String = "stopped", // "playing" | "ducked" | "paused" | "stopped"
    val playbackMode: String = "stopped",
    val duckPercent: Int = 0,
    val kind: String = "",
    val id: String = "",
    val title: String = "",
    val artist: String = "",
    val videoId: String = "",
    val stationId: String = "",
    val icyTitle: String = "",
    val isFavorite: Boolean = false,
    val queueSource: String = "",
    val queuePos: Int = 0,
    val queueTotal: Int = 0,
    val shuffle: Boolean = false,
    val repeat: String = "off",
    val hasNext: Boolean = false,
    val hasPrev: Boolean = false,
    val upNextTitle: String = ""
)

data class EQState(
    val enabled: Boolean = true,
    val preset: String = "flat",
    val bassDb: Float = 0f,
    val midDb: Float = 0f,
    val trebleDb: Float = 0f,
    val preampDb: Float = 0f,
    val dspAvgUs: Double = 0.0,
    val limitedSamples: Long = 0L
)

data class EQPresetInfo(
    val id: String,
    val name: String,
    val bassDb: Float,
    val midDb: Float,
    val trebleDb: Float
)

data class AudioBalanceState(
    val mediaGainDb: Float = 1.5f,
    val assistantGainDb: Float = -2.0f,
    val loudnessNorm: Boolean = true,
    val targetRmsDbfs: Float = -12.0f,
    val liveMediaInRms: Double = -120.0,
    val liveMediaOutRms: Double = -120.0,
    val liveNormGainDb: Double = 0.0,
    val mediaPeakDbfs: Double = -120.0,
    val duckTarget: Double = 1.0,
    val duckCurrent: Double = 1.0
)

data class DeviceHealth(
    val memTotalKb: Long = 0L,
    val memAvailableKb: Long = 0L,
    val selfRssKb: Long = 0L,
    val kwsRssKb: Long = 0L,
    val kwsPid: Int = 0,
    val arecordPid: Int = 0,
    val cpuPercent: Double = 0.0,
    val uptimeSec: Long = 0L,
    val load1m: Double = 0.0,
    val wifiRssiDbm: Int = 0,
    val health: String = "healthy"
)

data class ClovaStatus(
    val online: Boolean = false,
    val authError: Boolean = false,
    val deviceId: String = "",
    val name: String = "Clova ON+",
    val version: String = "",
    val stage: String = "",
    val pendingActivationCode: String = "",
    val tlsEnabled: Boolean = false,
    val tlsSha256: String = "",
    val ramOnly: Boolean = true,
    val state: String = "OFFLINE",
    val volume: Int = 45,
    val micMuted: Boolean = false,
    val bluetooth: Boolean = false,
    val wsConnected: Boolean = false,
    val radioStationCount: Int = 0,
    val playlistsCount: Int = 0,
    val favoritesCount: Int = 0,
    val historyCount: Int = 0,
    val nowPlaying: NowPlayingInfo = NowPlayingInfo(),
    val queue: QueueState = QueueState(),
    val eq: EQState = EQState(),
    val audioBalance: AudioBalanceState = AudioBalanceState(),
    val health: DeviceHealth = DeviceHealth()
)

val DEFAULT_EQ_PRESETS = listOf(
    EQPresetInfo("flat", "Flat", 0f, 0f, 0f),
    EQPresetInfo("bass_boost", "Bass Boost", 6.5f, -0.5f, 1.5f),
    EQPresetInfo("vocal", "Vocal", -2.0f, 4.5f, 2.0f),
    EQPresetInfo("pop", "Pop", 2.5f, 2.0f, 3.0f),
    EQPresetInfo("rock", "Rock", 4.5f, -1.5f, 4.0f),
    EQPresetInfo("jazz", "Jazz", 3.0f, 1.5f, 2.5f)
)
