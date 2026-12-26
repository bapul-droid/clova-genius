package com.clovagenius.app.ui.screens

import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import com.clovagenius.app.ui.ClovaController
import com.clovagenius.app.ui.theme.ClovaIcons
import kotlin.math.roundToInt

@Composable
fun SmartHubScreen(ctrl: ClovaController) {
    var subTab by remember { mutableIntStateOf(0) }
    val tabs = listOf("Cuaca", "Alarm", "Al-Quran", "Shalat")

    LaunchedEffect(subTab, ctrl.activeDeviceId) {
        when (subTab) {
            0 -> if (ctrl.weatherReport == null) ctrl.loadWeather()
            1 -> ctrl.loadAlarms()
            2 -> if (ctrl.quranCatalog.isEmpty() || ctrl.quranRadios.isEmpty()) ctrl.loadQuran()
            3 -> ctrl.loadPrayer()
        }
    }

    Column(Modifier.fillMaxSize()) {
        TabRow(selectedTabIndex = subTab) {
            tabs.forEachIndexed { idx, title ->
                Tab(
                    selected = subTab == idx,
                    onClick = { subTab = idx },
                    text = {
                        Text(
                            title,
                            maxLines = 1,
                            softWrap = false,
                            style = MaterialTheme.typography.labelMedium,
                            fontWeight = if (subTab == idx) FontWeight.Bold else FontWeight.Medium
                        )
                    }
                )
            }
        }
        when (subTab) {
            0 -> WeatherTab(ctrl)
            1 -> AlarmTab(ctrl)
            2 -> QuranTab(ctrl)
            3 -> PrayerTab(ctrl)
        }
    }
}

@Composable
private fun WeatherTab(ctrl: ClovaController) {
    var cityQuery by remember { mutableStateOf("") }
    val report = ctrl.weatherReport

    LazyColumn(
        modifier = Modifier.fillMaxSize().padding(14.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp)
    ) {
        item {
            Card(Modifier.fillMaxWidth()) {
                Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                        Text("Lokasi Default & Cuaca", style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.Bold)
                        IconButton(onClick = { ctrl.loadWeather() }) {
                            Icon(ClovaIcons.Refresh, contentDescription = "Muat ulang")
                        }
                    }
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                        OutlinedTextField(
                            value = cityQuery,
                            onValueChange = { cityQuery = it },
                            label = { Text("Cari kota (mis. Jakarta, Bandung)") },
                            singleLine = true,
                            modifier = Modifier.weight(1f)
                        )
                        Button(onClick = { ctrl.searchGeocode(cityQuery) }) { Text("Cari") }
                    }
                    ctrl.geocodeResults.forEach { loc ->
                        OutlinedButton(
                            onClick = { ctrl.saveDefaultLocation(loc); cityQuery = "" },
                            modifier = Modifier.fillMaxWidth()
                        ) {
                            Text("Pilih: ${loc.displayLabel} (${loc.timezone})")
                        }
                    }
                }
            }
        }

        if (ctrl.isLoadingWeather) {
            item { LinearProgressIndicator(Modifier.fillMaxWidth()) }
        }

        if (report != null) {
            item {
                Card(Modifier.fillMaxWidth()) {
                    Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        Text(report.location.displayLabel, style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.Bold)
                        Text(
                            "${String.format("%.1f", report.current.temperatureC)}°C • ${report.current.condition}",
                            style = MaterialTheme.typography.headlineSmall,
                            fontWeight = FontWeight.Bold
                        )
                        Text(
                            "Terasa ${String.format("%.1f", report.current.feelsLikeC)}°C • Lembap ${report.current.humidityPct}% • Angin ${String.format("%.1f", report.current.windKmh)} km/j",
                            style = MaterialTheme.typography.bodyMedium
                        )
                        if (report.stale) {
                            Text("Menampilkan cache terakhir (jaringan tidak tersedia)", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.error)
                        }
                    }
                }
            }
            if (report.hourly.isNotEmpty()) {
                item {
                    Text("Prakiraan Per Jam", style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.Bold)
                    Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        report.hourly.take(8).forEach { h ->
                            ElevatedCard {
                                Column(Modifier.padding(10.dp), horizontalAlignment = Alignment.CenterHorizontally) {
                                    Text(h.time.takeLast(5), style = MaterialTheme.typography.labelMedium, fontWeight = FontWeight.Bold)
                                    Text("${String.format("%.0f", h.temperatureC)}°C", style = MaterialTheme.typography.bodyMedium)
                                    Text("Hujan ${h.rainProbPct}%", style = MaterialTheme.typography.labelSmall)
                                }
                            }
                        }
                    }
                }
            }
            items(report.daily) { d ->
                Card(Modifier.fillMaxWidth()) {
                    Row(Modifier.fillMaxWidth().padding(12.dp), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                        Column {
                            Text(d.date, fontWeight = FontWeight.Bold)
                            Text("${d.condition} • Hujan ${d.rainProbPct}%", style = MaterialTheme.typography.bodySmall)
                        }
                        Text("${String.format("%.0f", d.tempMinC)}° / ${String.format("%.0f", d.tempMaxC)}°C", fontWeight = FontWeight.Bold)
                    }
                }
            }
        }
    }
}

@Composable
private fun AlarmTab(ctrl: ClovaController) {
    var timeText by remember { mutableStateOf("05:00") }
    var labelText by remember { mutableStateOf("") }
    var repeatMode by remember { mutableStateOf("daily") }
    var kindMode by remember { mutableStateOf("alarm") }
    val st = ctrl.schedulerState
    var alarmVolSlider by remember(st.alarmVolume) { mutableFloatStateOf(st.alarmVolume.toFloat()) }

    LazyColumn(
        modifier = Modifier.fillMaxSize().padding(14.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp)
    ) {
        st.ringing?.let { ring ->
            item {
                Card(
                    modifier = Modifier.fillMaxWidth(),
                    colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.errorContainer)
                ) {
                    Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Text("Sedang Berbunyi: ${ring.label}", fontWeight = FontWeight.Bold)
                        if (ring.message.isNotBlank()) Text(ring.message)
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            Button(onClick = { ctrl.dismissRinging() }) { Text("Matikan") }
                            OutlinedButton(onClick = { ctrl.snoozeRinging(5) }) { Text("Tunda 5m") }
                        }
                    }
                }
            }
        }

        item {
            Card(Modifier.fillMaxWidth()) {
                Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                        Text("Volume Alarm & Timer", style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.Bold)
                        Text("${alarmVolSlider.roundToInt()}%", fontWeight = FontWeight.Bold, color = MaterialTheme.colorScheme.primary)
                    }
                    Slider(
                        value = alarmVolSlider,
                        onValueChange = { alarmVolSlider = it },
                        onValueChangeFinished = { ctrl.setAlarmVolume(alarmVolSlider.roundToInt()) },
                        valueRange = 10f..100f
                    )
                    Row(
                        modifier = Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
                        horizontalArrangement = Arrangement.spacedBy(8.dp)
                    ) {
                        FilledTonalButton(
                            onClick = { ctrl.testAlarm("alarm") },
                            contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp)
                        ) { Text("Uji Alarm", maxLines = 1, softWrap = false) }
                        OutlinedButton(
                            onClick = { ctrl.testAlarm("timer") },
                            contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp)
                        ) { Text("Uji Timer", maxLines = 1, softWrap = false) }
                        OutlinedButton(
                            onClick = { ctrl.dismissRinging() },
                            contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp)
                        ) { Text("Hentikan", maxLines = 1, softWrap = false) }
                    }
                }
            }
        }

        item {
            Card(Modifier.fillMaxWidth()) {
                Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text("Timer Cepat", style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.Bold)
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        listOf(1, 5, 10, 15).forEach { m ->
                            FilledTonalButton(onClick = { ctrl.addTimer(m) }, contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp)) {
                                Text("${m}m")
                            }
                        }
                    }
                }
            }
        }

        item {
            Card(Modifier.fillMaxWidth()) {
                Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text("Tambah Alarm / Pengingat", style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.Bold)
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        FilterChip(selected = kindMode == "alarm", onClick = { kindMode = "alarm" }, label = { Text("Alarm") })
                        FilterChip(selected = kindMode == "reminder", onClick = { kindMode = "reminder" }, label = { Text("Pengingat") })
                    }
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        OutlinedTextField(
                            value = timeText,
                            onValueChange = { timeText = it },
                            label = { Text("Jam (HH:MM)") },
                            singleLine = true,
                            modifier = Modifier.width(120.dp)
                        )
                        OutlinedTextField(
                            value = labelText,
                            onValueChange = { labelText = it },
                            label = { Text(if (kindMode == "alarm") "Label alarm" else "Pesan pengingat") },
                            singleLine = true,
                            modifier = Modifier.weight(1f)
                        )
                    }
                    if (kindMode == "alarm") {
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            listOf("once" to "Sekali", "daily" to "Harian", "weekdays" to "Hari Kerja").forEach { (k, lbl) ->
                                FilterChip(selected = repeatMode == k, onClick = { repeatMode = k }, label = { Text(lbl) })
                            }
                        }
                    }
                    Button(
                        onClick = {
                            if (kindMode == "alarm") ctrl.addAlarm(labelText, timeText, repeatMode)
                            else ctrl.addReminder(labelText.ifBlank { "Pengingat" }, timeText)
                            labelText = ""
                        },
                        modifier = Modifier.fillMaxWidth()
                    ) { Text("Simpan Jadwal") }
                }
            }
        }

        items(st.items, key = { it.id }) { item ->
            Card(Modifier.fillMaxWidth()) {
                Row(Modifier.fillMaxWidth().padding(12.dp), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                    Column(Modifier.weight(1f)) {
                        val badge = when (item.kind) {
                            "timer" -> "Timer (${item.remainingSec}d)"
                            "reminder" -> "Pengingat • ${item.time}"
                            else -> "${item.time} • ${item.repeat}"
                        }
                        Text(item.label.ifBlank { item.kind }, fontWeight = FontWeight.Bold)
                        Text(badge, style = MaterialTheme.typography.bodySmall)
                        if (item.message.isNotBlank() && item.message != item.label) {
                            Text(item.message, style = MaterialTheme.typography.labelSmall)
                        }
                    }
                    Switch(checked = item.enabled, onCheckedChange = { ctrl.toggleAlarm(item.id, it) })
                    IconButton(onClick = { ctrl.deleteAlarm(item.id) }) {
                        Icon(ClovaIcons.Delete, contentDescription = "Hapus")
                    }
                }
            }
        }
    }
}

@Composable
private fun QuranTab(ctrl: ClovaController) {
    var search by remember { mutableStateOf("") }
    var quranMode by remember { mutableIntStateOf(0) } // 0 = 114 Surah, 1 = Radio Al-Quran 24 Jam
    val qStatus = ctrl.quranStatus

    Column(Modifier.fillMaxSize().padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
        Card(Modifier.fillMaxWidth()) {
            Column(Modifier.padding(12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                val heading = when {
                    qStatus.active && qStatus.mode == "radio" && qStatus.currentRadio != null ->
                        "LIVE 24 JAM • ${qStatus.currentRadio.name}"
                    qStatus.active && qStatus.currentSurahNumber > 0 ->
                        "Surah ${qStatus.currentSurahNumber}. ${qStatus.currentSurahName}"
                    else -> "Al-Quran Streaming & Radio 24 Jam"
                }
                Text(heading, style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.Bold)
                Text(
                    if (qStatus.mode == "radio" && qStatus.currentRadio != null)
                        "${qStatus.currentRadio.reciter} • ${qStatus.currentRadio.source}"
                    else "Qari: ${qStatus.qari.name}",
                    style = MaterialTheme.typography.bodySmall
                )
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedButton(onClick = { ctrl.prevSurah() }) { Icon(ClovaIcons.SkipPrev, contentDescription = "Prev") }
                    Button(onClick = { ctrl.togglePlayPause() }) {
                        Icon(if (ctrl.status.nowPlaying.state == "playing") ClovaIcons.Pause else ClovaIcons.Play, contentDescription = "Play/Pause")
                    }
                    OutlinedButton(onClick = { ctrl.stopMedia() }) { Icon(ClovaIcons.Stop, contentDescription = "Stop") }
                    OutlinedButton(onClick = { ctrl.nextSurah() }) { Icon(ClovaIcons.SkipNext, contentDescription = "Next") }
                }
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    FilterChip(
                        selected = quranMode == 0,
                        onClick = { quranMode = 0 },
                        label = { Text("114 Surah", maxLines = 1, softWrap = false) }
                    )
                    FilterChip(
                        selected = quranMode == 1,
                        onClick = { quranMode = 1 },
                        label = { Text("Radio Al-Quran 24 Jam", maxLines = 1, softWrap = false) }
                    )
                }
                if (quranMode == 0) {
                    Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        ctrl.quranQaris.forEach { q ->
                            FilterChip(
                                selected = qStatus.qari.id == q.id,
                                onClick = { ctrl.selectQari(q.id) },
                                label = { Text(q.name.substringBefore(" ")) }
                            )
                        }
                    }
                }
            }
        }

        if (quranMode == 0) {
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                OutlinedTextField(
                    value = search,
                    onValueChange = { search = it; ctrl.loadQuran(it) },
                    label = { Text("Cari surah (mis. Yasin, Al-Kahfi, 36)") },
                    singleLine = true,
                    modifier = Modifier.weight(1f)
                )
            }

            LazyColumn(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                items(ctrl.quranCatalog, key = { it.number }) { su ->
                    Card(Modifier.fillMaxWidth()) {
                        Row(Modifier.fillMaxWidth().padding(10.dp), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                            Column(Modifier.weight(1f)) {
                                Text("${su.number}. ${su.name} (${su.arabic})", fontWeight = FontWeight.Bold)
                                Text("${su.meaningId} • ${su.ayahs} ayat • ${su.revelation}", style = MaterialTheme.typography.labelSmall)
                            }
                            IconButton(onClick = { ctrl.playSurah(su.number.toString()) }) {
                                Icon(ClovaIcons.Play, contentDescription = "Putar")
                            }
                        }
                    }
                }
            }
        } else {
            LazyColumn(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                if (ctrl.quranRadios.isEmpty()) {
                    item {
                        Card(Modifier.fillMaxWidth()) {
                            Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                                Text("Katalog Radio Al-Quran 24 Jam belum dimuat.", style = MaterialTheme.typography.bodySmall)
                                Button(onClick = { ctrl.loadQuran() }) { Text("Muat Katalog Radio") }
                            }
                        }
                    }
                } else {
                    items(ctrl.quranRadios, key = { it.id }) { st ->
                        val isCurrentRadio = qStatus.active && qStatus.mode == "radio" && qStatus.currentRadio?.id == st.id
                        Card(
                            modifier = Modifier.fillMaxWidth(),
                            colors = CardDefaults.cardColors(
                                containerColor = if (isCurrentRadio) MaterialTheme.colorScheme.primaryContainer.copy(alpha = 0.5f)
                                else MaterialTheme.colorScheme.surface
                            )
                        ) {
                            Row(
                                Modifier.fillMaxWidth().padding(12.dp),
                                horizontalArrangement = Arrangement.SpaceBetween,
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                Column(Modifier.weight(1f)) {
                                    Text(st.name, fontWeight = FontWeight.Bold)
                                    Text("${st.reciter} • ${st.style} • ${st.source}", style = MaterialTheme.typography.labelSmall)
                                }
                                FilledTonalIconButton(
                                    onClick = { ctrl.playQuranRadio(st.id) },
                                    enabled = !ctrl.isBusy
                                ) {
                                    Icon(ClovaIcons.Play, contentDescription = "Putar Radio")
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun PrayerTab(ctrl: ClovaController) {
    val pt = ctrl.prayerTimes
    var azanVolSlider by remember(pt?.azanVolume) { mutableFloatStateOf((pt?.azanVolume ?: 75).toFloat()) }

    LazyColumn(
        modifier = Modifier.fillMaxSize().padding(14.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp)
    ) {
        if (pt == null) {
            item {
                Button(onClick = { ctrl.loadPrayer() }) { Text("Muat Jadwal Shalat") }
            }
            return@LazyColumn
        }

        item {
            Card(Modifier.fillMaxWidth()) {
                Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text("${pt.location.displayLabel} • ${pt.date}", style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.Bold)
                    Text("${pt.methodName} (${pt.timezone})", style = MaterialTheme.typography.bodySmall)
                    if (pt.nextPrayer.isNotBlank()) {
                        Text("Berikutnya: ${pt.nextPrayer} pukul ${pt.nextTime}", style = MaterialTheme.typography.titleSmall, color = MaterialTheme.colorScheme.primary, fontWeight = FontWeight.Bold)
                    }
                    Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        ctrl.prayerMethods.forEach { m ->
                            FilterChip(
                                selected = pt.method == m.id,
                                onClick = { ctrl.setPrayerMethod(m.id) },
                                label = { Text(m.name.substringBefore(" (")) }
                            )
                        }
                    }
                    HorizontalDivider()
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                        Text("Volume Azan (Offline)", style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.Bold)
                        Text("${azanVolSlider.roundToInt()}%", fontWeight = FontWeight.Bold, color = MaterialTheme.colorScheme.primary)
                    }
                    Slider(
                        value = azanVolSlider,
                        onValueChange = { azanVolSlider = it },
                        onValueChangeFinished = { ctrl.setAzanVolume(azanVolSlider.roundToInt()) },
                        valueRange = 10f..100f
                    )
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(8.dp)
                    ) {
                        FilledTonalButton(
                            onClick = { ctrl.testAzan() },
                            modifier = Modifier.weight(1f),
                            contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp)
                        ) { Text("Uji Azan", maxLines = 1, softWrap = false) }
                        OutlinedButton(
                            onClick = { ctrl.dismissRinging() },
                            contentPadding = PaddingValues(horizontal = 16.dp, vertical = 8.dp)
                        ) { Text("Hentikan", maxLines = 1, softWrap = false) }
                    }
                }
            }
        }

        item {
            Card(Modifier.fillMaxWidth()) {
                Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text("Jadwal & Azan Otomatis (Default OFF)", style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.Bold)
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                        Text("Imsak / Terbit", style = MaterialTheme.typography.bodySmall)
                        Text("${pt.imsak} / ${pt.terbit}", fontWeight = FontWeight.Medium)
                    }
                    HorizontalDivider()
                    val prayers = listOf(
                        Triple("subuh", "Subuh", pt.subuh),
                        Triple("dzuhur", "Dzuhur", pt.dzuhur),
                        Triple("ashar", "Ashar", pt.ashar),
                        Triple("maghrib", "Maghrib", pt.maghrib),
                        Triple("isya", "Isya", pt.isya)
                    )
                    prayers.forEach { (key, label, timeStr) ->
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                            Column {
                                Text(label, fontWeight = FontWeight.Bold)
                                Text(timeStr, style = MaterialTheme.typography.bodyMedium)
                            }
                            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                Text("Azan", style = MaterialTheme.typography.labelSmall)
                                Switch(
                                    checked = pt.azanEnabled[key] == true,
                                    onCheckedChange = { ctrl.toggleAzan(key, it) }
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}
