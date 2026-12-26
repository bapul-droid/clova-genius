package com.clovagenius.app.model

// ---------- v1.5.0 Weather Intelligence ----------

data class WeatherLocationInfo(
    val name: String = "Jakarta",
    val admin1: String = "DKI Jakarta",
    val country: String = "Indonesia",
    val latitude: Double = -6.2088,
    val longitude: Double = 106.8456,
    val timezone: String = "Asia/Jakarta"
) {
    val displayLabel: String
        get() = listOf(name, admin1).filter { it.isNotBlank() }.joinToString(", ")
}

data class CurrentWeatherInfo(
    val time: String = "",
    val temperatureC: Double = 0.0,
    val feelsLikeC: Double = 0.0,
    val humidityPct: Int = 0,
    val windKmh: Double = 0.0,
    val precipitationMm: Double = 0.0,
    val condition: String = ""
)

data class HourlyWeatherPoint(
    val time: String = "",
    val temperatureC: Double = 0.0,
    val rainProbPct: Int = 0,
    val condition: String = ""
)

data class DailyWeatherPoint(
    val date: String = "",
    val tempMinC: Double = 0.0,
    val tempMaxC: Double = 0.0,
    val rainProbPct: Int = 0,
    val condition: String = "",
    val sunrise: String = "",
    val sunset: String = ""
)

data class WeatherReportInfo(
    val provider: String = "open-meteo",
    val cached: Boolean = false,
    val stale: Boolean = false,
    val location: WeatherLocationInfo = WeatherLocationInfo(),
    val current: CurrentWeatherInfo = CurrentWeatherInfo(),
    val hourly: List<HourlyWeatherPoint> = emptyList(),
    val daily: List<DailyWeatherPoint> = emptyList(),
    val summaryId: String = ""
)

// ---------- v1.5.0 Local Scheduler (Alarm, Timer, Reminder) ----------

data class ScheduleItemInfo(
    val id: String = "",
    val kind: String = "alarm", // alarm | timer | reminder
    val label: String = "",
    val message: String = "",
    val enabled: Boolean = true,
    val repeat: String = "once", // once | daily | weekdays
    val time: String = "00:00",
    val days: List<Int> = emptyList(),
    val durationSec: Int = 0,
    val remainingSec: Long = 0L
)

data class RingingEventInfo(
    val id: String = "",
    val kind: String = "",
    val label: String = "",
    val message: String = ""
)

data class SchedulerListState(
    val clockValid: Boolean = true,
    val localTime: String = "",
    val items: List<ScheduleItemInfo> = emptyList(),
    val ringing: RingingEventInfo? = null,
    val alarmVolume: Int = 80,
    val firedCount: Int = 0,
    val missedCount: Int = 0
)

// ---------- v1.5.0 Al-Qur'an Streaming ----------

data class SurahCatalogItem(
    val number: Int,
    val name: String,
    val arabic: String = "",
    val meaningId: String = "",
    val ayahs: Int = 0,
    val revelation: String = ""
)

data class QariItem(
    val id: String,
    val name: String,
    val style: String = "Murattal",
    val source: String = "QuranicAudio"
)

data class QuranRadioItem(
    val id: String,
    val name: String,
    val reciter: String = "",
    val style: String = "24 Jam Live",
    val url: String = "",
    val source: String = "MP3Quran.net"
)

data class QuranStatusInfo(
    val active: Boolean = false,
    val mode: String = "surah", // "surah" | "radio"
    val currentSurahNumber: Int = 0,
    val currentSurahName: String = "",
    val currentRadio: QuranRadioItem? = null,
    val qari: QariItem = QariItem("alafasy", "Mishary Rashid Alafasy")
)

// ---------- v1.5.0 Prayer Times & Auto-Azan ----------

data class PrayerMethodInfo(
    val id: String,
    val name: String
)

data class PrayerTimesInfo(
    val date: String = "",
    val location: WeatherLocationInfo = WeatherLocationInfo(),
    val method: String = "kemenag",
    val methodName: String = "Kemenag RI (SIHAT)",
    val timezone: String = "Asia/Jakarta",
    val imsak: String = "--:--",
    val subuh: String = "--:--",
    val terbit: String = "--:--",
    val dzuhur: String = "--:--",
    val ashar: String = "--:--",
    val maghrib: String = "--:--",
    val isya: String = "--:--",
    val nextPrayer: String = "",
    val nextTime: String = "",
    val azanEnabled: Map<String, Boolean> = mapOf(
        "subuh" to false,
        "dzuhur" to false,
        "ashar" to false,
        "maghrib" to false,
        "isya" to false
    ),
    val azanVolume: Int = 75
)
