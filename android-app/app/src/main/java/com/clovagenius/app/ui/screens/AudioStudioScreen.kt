package com.clovagenius.app.ui.screens

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import com.clovagenius.app.model.DEFAULT_EQ_PRESETS
import com.clovagenius.app.ui.ClovaController
import kotlin.math.roundToInt

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun AudioStudioScreen(ctrl: ClovaController) {
    val st = ctrl.status
    val eq = st.eq
    val bal = st.audioBalance

    if (ctrl.activeDevice == null) {
        Box(Modifier.fillMaxSize().padding(24.dp), contentAlignment = Alignment.Center) {
            Text("Hubungkan perangkat Clova untuk menggunakan Audio Studio.", color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        return
    }

    var volSlider by remember(st.volume) { mutableFloatStateOf(st.volume.toFloat()) }
    var mediaGain by remember(bal.mediaGainDb) { mutableFloatStateOf(bal.mediaGainDb) }
    var assistGain by remember(bal.assistantGainDb) { mutableFloatStateOf(bal.assistantGainDb) }
    var bass by remember(eq.bassDb) { mutableFloatStateOf(eq.bassDb) }
    var mid by remember(eq.midDb) { mutableFloatStateOf(eq.midDb) }
    var treble by remember(eq.trebleDb) { mutableFloatStateOf(eq.trebleDb) }

    LazyColumn(
        modifier = Modifier.fillMaxSize().padding(horizontal = 16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
        contentPadding = PaddingValues(vertical = 12.dp)
    ) {
        // 1. Master Volume & Independent Gains
        item {
            Card(shape = RoundedCornerShape(16.dp)) {
                Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                        Text("Volume & Gain Balancing", style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
                        TextButton(onClick = { ctrl.resetAudioBalance() }) { Text("Reset Gain") }
                    }

                    LabeledSlider(
                        label = "Master Volume",
                        valueText = "${volSlider.roundToInt()}%",
                        value = volSlider,
                        range = 10f..100f,
                        onValueChange = {
                            volSlider = it
                            ctrl.setVolumeRealtime(it.roundToInt())
                        }
                    )

                    LabeledSlider(
                        label = "Media Gain (Radio & YouTube)",
                        valueText = "%+.1f dB".format(mediaGain),
                        value = mediaGain,
                        range = -12f..12f,
                        onValueChange = {
                            val v = (it * 2f).roundToInt() / 2f
                            mediaGain = v
                            ctrl.updateAudioBalanceRealtime(mediaGainDb = v)
                        }
                    )

                    LabeledSlider(
                        label = "Assistant Gain (Xiaozhi & Chime)",
                        valueText = "%+.1f dB".format(assistGain),
                        value = assistGain,
                        range = -12f..6f,
                        onValueChange = {
                            val v = (it * 2f).roundToInt() / 2f
                            assistGain = v
                            ctrl.updateAudioBalanceRealtime(assistantGainDb = v)
                        }
                    )

                    HorizontalDivider(color = MaterialTheme.colorScheme.outline.copy(alpha = 0.25f))

                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                        Column(Modifier.weight(1f)) {
                            Text("Loudness Normalization", style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.Medium)
                            Text(
                                "Auto-leveling Radio & YouTube (target ${bal.targetRmsDbfs} dBFS, anti-clipping)",
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                        }
                        Switch(
                            checked = bal.loudnessNorm,
                            onCheckedChange = { ctrl.updateAudioBalanceRealtime(loudnessNorm = it) }
                        )
                    }

                    // Live RMS & Limiter Telemetry strip
                    Surface(shape = RoundedCornerShape(10.dp), color = MaterialTheme.colorScheme.surfaceVariant) {
                        Row(
                            Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 8.dp),
                            horizontalArrangement = Arrangement.SpaceBetween
                        ) {
                            Text("In: %.1f dB".format(bal.liveMediaInRms), style = MaterialTheme.typography.labelSmall)
                            Text("AGC: %+.1f dB".format(bal.liveNormGainDb), style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.primary)
                            Text("Out: %.1f dB".format(bal.liveMediaOutRms), style = MaterialTheme.typography.labelSmall)
                            Text("Pk: %.1f".format(bal.mediaPeakDbfs), style = MaterialTheme.typography.labelSmall)
                        }
                    }
                }
            }
        }

        // 2. Shared Realtime Equalizer (6 Presets + Custom 3-Band)
        item {
            Card(shape = RoundedCornerShape(16.dp)) {
                Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                        Column {
                            Text("Shared Realtime Equalizer", style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
                            Text(
                                "Radio, YouTube & Bluetooth • Suara AI Bypass • DSP %.1f µs".format(eq.dspAvgUs),
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                        }
                        TextButton(onClick = { ctrl.resetEQ() }) { Text("Flat") }
                    }

                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp)
                    ) {
                        DEFAULT_EQ_PRESETS.forEach { p ->
                            FilterChip(
                                selected = eq.preset == p.id,
                                onClick = { ctrl.setEQPresetRealtime(p.id) },
                                label = { Text(p.name) }
                            )
                        }
                        FilterChip(
                            selected = eq.preset == "custom",
                            onClick = {},
                            label = { Text("Custom") }
                        )
                    }

                    LabeledSlider(
                        label = "Bass (125 Hz Low-Shelf)",
                        valueText = "%+.1f dB".format(bass),
                        value = bass,
                        range = -12f..12f,
                        onValueChange = {
                            val v = (it * 2f).roundToInt() / 2f
                            bass = v
                            ctrl.setEQCustomRealtime(v, mid, treble)
                        }
                    )

                    LabeledSlider(
                        label = "Mid (1 kHz Vocal/Presence)",
                        valueText = "%+.1f dB".format(mid),
                        value = mid,
                        range = -12f..12f,
                        onValueChange = {
                            val v = (it * 2f).roundToInt() / 2f
                            mid = v
                            ctrl.setEQCustomRealtime(bass, v, treble)
                        }
                    )

                    LabeledSlider(
                        label = "Treble (7 kHz High-Shelf)",
                        valueText = "%+.1f dB".format(treble),
                        value = treble,
                        range = -12f..12f,
                        onValueChange = {
                            val v = (it * 2f).roundToInt() / 2f
                            treble = v
                            ctrl.setEQCustomRealtime(bass, mid, v)
                        }
                    )

                    Text(
                        "Preamp adaptif: %.2f dB • Soft-limiter aktif (zero clipping)".format(eq.preampDb),
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                }
            }
        }
    }
}

@Composable
private fun LabeledSlider(
    label: String,
    valueText: String,
    value: Float,
    range: ClosedFloatingPointRange<Float>,
    onValueChange: (Float) -> Unit
) {
    Column {
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
            Text(label, style = MaterialTheme.typography.bodySmall, fontWeight = FontWeight.Medium)
            Text(valueText, style = MaterialTheme.typography.labelMedium, fontWeight = FontWeight.Bold, color = MaterialTheme.colorScheme.primary)
        }
        Slider(value = value.coerceIn(range), onValueChange = onValueChange, valueRange = range)
    }
}
