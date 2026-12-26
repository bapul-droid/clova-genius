package com.clovagenius.app.ui.screens

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import com.clovagenius.app.model.AppThemeMode
import com.clovagenius.app.ui.ClovaController

@Composable
fun SettingsScreen(ctrl: ClovaController) {
    val st = ctrl.status
    val h = st.health
    val dev = ctrl.activeDevice

    LazyColumn(
        modifier = Modifier.fillMaxSize().padding(horizontal = 16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
        contentPadding = PaddingValues(vertical = 12.dp)
    ) {
        // 1. Appearance (Dark / Light / System)
        item {
            Card(shape = RoundedCornerShape(16.dp)) {
                Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text("Tampilan Aplikasi", style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        AppThemeMode.entries.forEach { mode ->
                            FilterChip(
                                selected = ctrl.themeMode == mode,
                                onClick = { ctrl.setTheme(mode) },
                                label = { Text(mode.label) }
                            )
                        }
                    }
                }
            }
        }

        if (dev != null) {
            // 2. Bluetooth & AI Assistant Status
            item {
                Card(shape = RoundedCornerShape(16.dp)) {
                    Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                        Text("Konektivitas & AI Assistant", style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                            Column(Modifier.weight(1f)) {
                                Text("Mode Bluetooth Speaker", style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.Medium)
                                Text(
                                    if (st.bluetooth) "Aktif (Clova ON+ A2DP + Shared EQ)" else "Nonaktif (Mode Xiaozhi & Standalone Media)",
                                    style = MaterialTheme.typography.labelSmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant
                                )
                            }
                            Switch(
                                checked = st.bluetooth,
                                enabled = st.online && !ctrl.isBusy,
                                onCheckedChange = { ctrl.toggleBluetooth(it) }
                            )
                        }
                        HorizontalDivider(color = MaterialTheme.colorScheme.outline.copy(alpha = 0.25f))
                        InfoRow("Status Asisten AI", st.state)
                        InfoRow("Wake Word (microWakeWord)", if (h.kwsPid > 0) "Aktif (PID ${h.kwsPid}, ${h.kwsRssKb / 1024} MiB)" else "Tidak aktif")
                        InfoRow("Mikrofon", if (st.micMuted) "Mute" else "Aktif (arecord PID ${h.arecordPid})")
                        InfoRow("Cloud Xiaozhi WS", if (st.wsConnected) "Terhubung (sesi aktif)" else "Siaga (on-demand)")
                        if (st.pendingActivationCode.isNotBlank()) {
                            InfoRow("Kode Aktivasi Xiaozhi", "${st.pendingActivationCode} (buka xiaozhi.me)")
                        }
                    }
                }
            }

            // 3. Firmware & Hardware Health
            item {
                Card(shape = RoundedCornerShape(16.dp)) {
                    Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        Text("Firmware & Kesehatan Perangkat", style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
                        InfoRow("Perangkat", "${dev.name} (${dev.host}:${dev.port})")
                        InfoRow("Device ID", st.deviceId.ifBlank { dev.id })
                        InfoRow("Firmware", "Clova Genius ${formatFirmwareLabel(st.version)}")
                        InfoRow("Transport LAN", if (dev.useTls) "HTTPS TLS 1.2+ (Pinned ${dev.tlsSha256.take(12)}...)" else "HTTP (Stage 6 LAB)")
                        InfoRow("Mode Penyimpanan", if (st.ramOnly) "RAM-only (0 NAND write)" else "NAND Atomik (Debounced)")
                        InfoRow("Kesehatan Sistem", h.health.uppercase())

                        if (h.memTotalKb > 0) {
                            val usedKb = (h.memTotalKb - h.memAvailableKb).coerceAtLeast(0L)
                            val frac = (usedKb.toFloat() / h.memTotalKb.toFloat()).coerceIn(0f, 1f)
                            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                                    Text("RAM Tersedia", style = MaterialTheme.typography.bodySmall)
                                    Text("${h.memAvailableKb / 1024} MiB / ${h.memTotalKb / 1024} MiB (App ${h.selfRssKb / 1024} MiB)", style = MaterialTheme.typography.labelSmall, fontWeight = FontWeight.SemiBold)
                                }
                                LinearProgressIndicator(progress = { frac }, modifier = Modifier.fillMaxWidth().height(8.dp))
                            }
                        }

                        InfoRow("CPU & Load (1m)", "%.1f%% • load %.2f".format(h.cpuPercent, h.load1m))
                        InfoRow("Uptime", formatUptime(h.uptimeSec))
                        InfoRow("Sinyal Wi-Fi", if (h.wifiRssiDbm != 0) "${h.wifiRssiDbm} dBm" else "-")
                    }
                }
            }

            // 4. Security / Unpair
            item {
                OutlinedButton(
                    onClick = { ctrl.removeDevice(dev, revokeRemote = true) },
                    modifier = Modifier.fillMaxWidth(),
                    colors = ButtonDefaults.outlinedButtonColors(contentColor = MaterialTheme.colorScheme.error)
                ) {
                    Text("Putuskan & Cabut Token Perangkat Ini")
                }
            }
        }
    }
}

@Composable
private fun InfoRow(label: String, value: String) {
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
        Text(label, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        Text(value, style = MaterialTheme.typography.bodySmall, fontWeight = FontWeight.Medium)
    }
}

internal fun formatFirmwareLabel(raw: String): String {
    val clean = raw.trim().removePrefix("v").removePrefix("V")
    if (clean.isEmpty()) return "v1.3.0 Hybrid"
    val lower = clean.lowercase()
    if (lower.startsWith("1.3.0-hybrid") || lower == "1.3.0") return "v1.3.0 Hybrid"
    return "v$clean"
}

private fun formatUptime(sec: Long): String {
    if (sec <= 0) return "-"
    val days = sec / 86400
    val hrs = (sec % 86400) / 3600
    val mins = (sec % 3600) / 60
    return if (days > 0) "${days}h ${hrs}j ${mins}m" else "${hrs}j ${mins}m"
}
