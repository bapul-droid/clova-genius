package com.clovagenius.app.ui.screens

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.relocation.BringIntoViewRequester
import androidx.compose.foundation.relocation.bringIntoViewRequester
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.focus.onFocusEvent
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.clovagenius.app.model.ClovaDevice
import com.clovagenius.app.model.DiscoveredClova
import com.clovagenius.app.ui.ClovaController
import com.clovagenius.app.ui.theme.ClovaIcons
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

internal fun sanitizeManualHostInput(raw: String): String =
    raw.filter { it.isLetterOrDigit() || it == '.' || it == '-' }.take(64)

internal fun sanitizeManualPortInput(raw: String): String =
    raw.filter { it.isDigit() }.take(5)

internal fun parseManualPort(raw: String, fallback: Int = 18443): Int {
    val p = raw.trim().toIntOrNull() ?: return fallback
    return if (p in 1..65535) p else fallback
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
fun DevicesScreen(ctrl: ClovaController) {
    var manualHost by rememberSaveable { mutableStateOf("") }
    var manualPort by rememberSaveable { mutableStateOf("18443") }
    var showManualAdvanced by rememberSaveable { mutableStateOf(false) }
    var pairTarget by remember { mutableStateOf<DiscoveredClova?>(null) }
    var pairPin by remember { mutableStateOf("") }
    var pairToken by remember { mutableStateOf("") }
    var pairName by remember { mutableStateOf("") }
    var pairMode by remember { mutableStateOf("physical") } // "physical" | "pin" | "token"
    var renameTarget by remember { mutableStateOf<ClovaDevice?>(null) }
    var renameInput by remember { mutableStateOf("") }

    val listState = rememberLazyListState()
    val scope = rememberCoroutineScope()
    val focusManager = LocalFocusManager.current
    val manualBringIntoView = remember { BringIntoViewRequester() }

    val submitManualProbe = {
        focusManager.clearFocus()
        val host = manualHost.trim()
        if (host.isNotEmpty()) {
            ctrl.probeManualHost(host, parseManualPort(manualPort)) { found ->
                pairTarget = found
                pairName = ctrl.devices.firstOrNull { it.id == found.deviceId }?.name ?: found.name
                pairPin = ""
                pairToken = ""
            }
        }
    }

    LazyColumn(
        state = listState,
        modifier = Modifier
            .fillMaxSize()
            .padding(horizontal = 16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
        contentPadding = PaddingValues(top = 12.dp, bottom = 24.dp)
    ) {
        // 1. Perangkat Tersimpan PALING ATAS
        item {
            Text(
                "Perangkat Clova Tersimpan (${ctrl.devices.size})",
                style = MaterialTheme.typography.titleSmall,
                fontWeight = FontWeight.SemiBold
            )
        }

        if (ctrl.devices.isEmpty()) {
            item {
                Card(
                    shape = RoundedCornerShape(14.dp),
                    colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceVariant)
                ) {
                    Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Text(
                            "Belum ada Clova terhubung",
                            style = MaterialTheme.typography.titleSmall,
                            fontWeight = FontWeight.SemiBold
                        )
                        Text(
                            "Ketuk Pindai LAN di bawah, pilih Clova yang ditemukan, lalu pairing via Tombol O (tahan >=2d saat LED biru) atau PIN 6 digit.",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                    }
                }
            }
        } else {
            items(ctrl.devices, key = { it.id }) { dev ->
                val isSelected = dev.id == ctrl.activeDevice?.id
                val online = ctrl.deviceOnlineMap[dev.id] ?: (isSelected && ctrl.status.online)
                DeviceCard(
                    dev = dev,
                    isSelected = isSelected,
                    online = online,
                    authError = isSelected && ctrl.status.authError,
                    onSelect = { ctrl.selectDevice(dev.id) },
                    onRename = {
                        renameTarget = dev
                        renameInput = dev.name
                    },
                    onRepair = {
                        pairTarget = DiscoveredClova(dev.id, dev.name, dev.host, dev.port, dev.model, dev.firmware, "", true, dev.useTls, dev.tlsSha256)
                        pairName = dev.name
                        pairPin = ""
                        pairToken = ""
                    },
                    onDelete = { ctrl.removeDevice(dev) }
                )
            }
        }

        // 2. Penemuan LAN Clova (UTAMA — full-width button agar tidak pernah terpotong di layar kecil)
        item {
            Card(
                shape = RoundedCornerShape(16.dp),
                colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
            ) {
                Column(
                    modifier = Modifier.fillMaxWidth().padding(14.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp)
                ) {
                    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text(
                            "Penemuan LAN Clova",
                            style = MaterialTheme.typography.titleMedium,
                            fontWeight = FontWeight.SemiBold
                        )
                        Text(
                            "UDP Broadcast :18081 • Pilih perangkat hasil pindai untuk pairing cepat",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                    }
                    Button(
                        onClick = { ctrl.scanLanDevices() },
                        enabled = !ctrl.isScanning,
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        Icon(ClovaIcons.Refresh, contentDescription = null, modifier = Modifier.size(18.dp))
                        Spacer(Modifier.width(8.dp))
                        Text(if (ctrl.isScanning) "Memindai Jaringan..." else "Pindai LAN")
                    }
                }
            }
        }

        if (ctrl.discovered.isNotEmpty()) {
            item {
                Text(
                    "Terdeteksi di Jaringan (${ctrl.discovered.size})",
                    style = MaterialTheme.typography.titleSmall,
                    fontWeight = FontWeight.SemiBold
                )
            }
            items(ctrl.discovered, key = { "${it.deviceId}_${it.host}" }) { d ->
                val already = ctrl.devices.any { it.id == d.deviceId && it.isPaired }
                Card(shape = RoundedCornerShape(14.dp)) {
                    Row(
                        modifier = Modifier.fillMaxWidth().padding(14.dp),
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text(
                                d.name,
                                style = MaterialTheme.typography.titleSmall,
                                fontWeight = FontWeight.SemiBold,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis
                            )
                            Text(
                                "${d.host}:${d.port} • ${if (d.tls) "TLS" else "HTTP"} • ${formatFirmwareLabel(d.version)}",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                                maxLines = 2,
                                overflow = TextOverflow.Ellipsis
                            )
                            val fpShort = if (d.tlsSha256.length >= 12) " • TLS ${d.tlsSha256.take(12)}..." else ""
                            Text(
                                "ID: ${d.deviceId}$fpShort",
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis
                            )
                        }
                        Button(
                            onClick = {
                                pairTarget = d
                                pairName = ctrl.devices.firstOrNull { it.id == d.deviceId }?.name ?: d.name
                                pairPin = ""
                                pairToken = ""
                            },
                            contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp)
                        ) {
                            Text(if (already) "Pair Ulang" else "Pairing", maxLines = 1)
                        }
                    }
                }
            }
        }

        // 3. Lanjutan: Pairing Manual IP (COLLAPSED secara default sebagai fallback bila UDP diblokir)
        item {
            Card(
                shape = RoundedCornerShape(16.dp),
                colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface),
                modifier = Modifier
                    .fillMaxWidth()
                    .bringIntoViewRequester(manualBringIntoView)
            ) {
                Column(Modifier.fillMaxWidth().padding(14.dp)) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(RoundedCornerShape(10.dp))
                            .clickable {
                                showManualAdvanced = !showManualAdvanced
                                if (showManualAdvanced) {
                                    scope.launch {
                                        delay(120)
                                        manualBringIntoView.bringIntoView()
                                    }
                                }
                            }
                            .padding(vertical = 4.dp),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        Column(Modifier.weight(1f)) {
                            Text(
                                "Lanjutan: Pairing Manual (IP LAN)",
                                style = MaterialTheme.typography.titleSmall,
                                fontWeight = FontWeight.SemiBold
                            )
                            Text(
                                "Fallback jika router memblokir UDP broadcast",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                        }
                        Icon(
                            ClovaIcons.ChevronDown,
                            contentDescription = if (showManualAdvanced) "Tutup Lanjutan" else "Buka Lanjutan",
                            modifier = Modifier
                                .size(20.dp)
                                .rotate(if (showManualAdvanced) 180f else 0f),
                            tint = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                    }

                    AnimatedVisibility(visible = showManualAdvanced) {
                        Column(
                            modifier = Modifier.fillMaxWidth().padding(top = 12.dp),
                            verticalArrangement = Arrangement.spacedBy(10.dp)
                        ) {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                OutlinedTextField(
                                    value = manualHost,
                                    onValueChange = { manualHost = sanitizeManualHostInput(it) },
                                    label = { Text("IP Clova") },
                                    placeholder = { Text("192.168.x.x") },
                                    singleLine = true,
                                    keyboardOptions = KeyboardOptions(
                                        keyboardType = KeyboardType.Decimal,
                                        imeAction = ImeAction.Next
                                    ),
                                    modifier = Modifier
                                        .weight(1f)
                                        .onFocusEvent { ev ->
                                            if (ev.isFocused) {
                                                scope.launch {
                                                    delay(180)
                                                    manualBringIntoView.bringIntoView()
                                                }
                                            }
                                        }
                                )
                                OutlinedTextField(
                                    value = manualPort,
                                    onValueChange = { manualPort = sanitizeManualPortInput(it) },
                                    label = { Text("Port") },
                                    singleLine = true,
                                    keyboardOptions = KeyboardOptions(
                                        keyboardType = KeyboardType.Number,
                                        imeAction = ImeAction.Done
                                    ),
                                    keyboardActions = KeyboardActions(onDone = { submitManualProbe() }),
                                    modifier = Modifier
                                        .width(104.dp)
                                        .onFocusEvent { ev ->
                                            if (ev.isFocused) {
                                                scope.launch {
                                                    delay(180)
                                                    manualBringIntoView.bringIntoView()
                                                }
                                            }
                                        }
                                )
                            }
                            FilledTonalButton(
                                onClick = submitManualProbe,
                                enabled = !ctrl.isBusy && manualHost.trim().isNotEmpty(),
                                modifier = Modifier.fillMaxWidth()
                            ) {
                                Text("Hubungkan via IP (HTTPS)")
                            }
                        }
                    }
                }
            }
        }
    }

    renameTarget?.let { target ->
        AlertDialog(
            onDismissRequest = { renameTarget = null },
            title = { Text("Ubah Nama Lokal") },
            text = {
                Column(
                    modifier = Modifier.verticalScroll(rememberScrollState()),
                    verticalArrangement = Arrangement.spacedBy(8.dp)
                ) {
                    Text(
                        "ID: ${target.id} (${target.host})",
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                    OutlinedTextField(
                        value = renameInput,
                        onValueChange = { renameInput = it },
                        label = { Text("Nama Perangkat Lokal") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth()
                    )
                }
            },
            confirmButton = {
                Button(
                    enabled = renameInput.trim().isNotEmpty(),
                    onClick = {
                        ctrl.renameDevice(target.id, renameInput)
                        renameTarget = null
                    }
                ) { Text("Simpan") }
            },
            dismissButton = {
                TextButton(onClick = { renameTarget = null }) { Text("Batal") }
            }
        )
    }

    pairTarget?.let { target ->
        AlertDialog(
            onDismissRequest = { pairTarget = null },
            title = { Text("Pairing Aman — ${target.host}") },
            text = {
                Column(
                    modifier = Modifier.verticalScroll(rememberScrollState()),
                    verticalArrangement = Arrangement.spacedBy(10.dp)
                ) {
                    Text(
                        if (target.tls) "Terkunci TLS (SHA256: ${target.tlsSha256.take(16)}...). Tahan tombol O 2 detik di Clova hingga LED biru & nada pairing."
                        else "Setiap Clova menerbitkan token unik per perangkat. Tidak ada token universal.",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                    OutlinedTextField(
                        value = pairName,
                        onValueChange = { pairName = it },
                        label = { Text("Nama Perangkat (opsional)") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth()
                    )
                    Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        FilterChip(selected = pairMode == "physical", onClick = { pairMode = "physical" }, label = { Text("Tombol O") })
                        FilterChip(selected = pairMode == "pin", onClick = { pairMode = "pin" }, label = { Text("PIN 6 Digit") })
                        FilterChip(selected = pairMode == "token", onClick = { pairMode = "token" }, label = { Text("Token") })
                    }
                    when (pairMode) {
                        "physical" -> {
                            Text(
                                "Pastikan LED Clova menyala biru (tahan tombol O >= 2 detik saat di LAN), pastikan TLS SHA256 cocok, lalu ketuk Hubungkan.",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                        }
                        "pin" -> {
                            OutlinedTextField(
                                value = pairPin,
                                onValueChange = { pairPin = it.filter { c -> c.isDigit() }.take(6) },
                                label = { Text("PIN Pairing (6 digit)") },
                                supportingText = {
                                    Text("Tahan Mute >=5d -> buka 192.168.4.1 -> ketuk 'Buat PIN Pairing Android (5 menit)' -> Batal -> masukkan PIN di sini.")
                                },
                                singleLine = true,
                                keyboardOptions = KeyboardOptions(
                                    keyboardType = KeyboardType.Number,
                                    imeAction = ImeAction.Done
                                ),
                                modifier = Modifier.fillMaxWidth()
                            )
                        }
                        else -> {
                            OutlinedTextField(
                                value = pairToken,
                                onValueChange = { pairToken = it.trim() },
                                label = { Text("Token Perangkat (64 hex)") },
                                singleLine = true,
                                modifier = Modifier.fillMaxWidth()
                            )
                        }
                    }
                }
            },
            confirmButton = {
                Button(
                    enabled = !ctrl.isBusy && when (pairMode) {
                        "physical" -> true
                        "pin" -> pairPin.length == 6
                        else -> pairToken.length >= 32
                    },
                    onClick = {
                        when (pairMode) {
                            "physical" -> ctrl.pairWithPhysicalButton(target, pairName) { pairTarget = null }
                            "pin" -> ctrl.pairWithPin(target, pairPin, pairName) { pairTarget = null }
                            else -> ctrl.addWithDirectToken(target, pairToken, pairName) { pairTarget = null }
                        }
                    }
                ) {
                    Text(if (ctrl.isBusy) "Memproses..." else "Hubungkan")
                }
            },
            dismissButton = {
                TextButton(onClick = { pairTarget = null }) { Text("Batal") }
            }
        )
    }
}

@Composable
private fun DeviceCard(
    dev: ClovaDevice,
    isSelected: Boolean,
    online: Boolean,
    authError: Boolean,
    onSelect: () -> Unit,
    onRename: () -> Unit,
    onRepair: () -> Unit,
    onDelete: () -> Unit
) {
    val container = if (isSelected) MaterialTheme.colorScheme.primaryContainer.copy(alpha = 0.55f) else MaterialTheme.colorScheme.surface
    Card(
        shape = RoundedCornerShape(16.dp),
        colors = CardDefaults.cardColors(containerColor = container),
        modifier = Modifier.fillMaxWidth().clickable { onSelect() }
    ) {
        Row(Modifier.padding(14.dp), verticalAlignment = Alignment.CenterVertically) {
            Box(
                Modifier.size(12.dp).clip(CircleShape).background(
                    when {
                        authError -> Color(0xFFF59E0B)
                        online -> Color(0xFF22C55E)
                        else -> Color(0xFF94A3B8)
                    }
                )
            )
            Spacer(Modifier.width(10.dp))
            Column(Modifier.weight(1f)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(
                        dev.name,
                        style = MaterialTheme.typography.titleMedium,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f, fill = false)
                    )
                    if (isSelected) {
                        AssistChip(onClick = {}, label = { Text("Aktif") })
                    }
                }
                Text(
                    "${dev.host}:${dev.port} • ${if (dev.useTls) "TLS Pinned" else "HTTP"} • " + when {
                        authError -> "Token perlu pair ulang"
                        online -> "Online"
                        else -> "Offline"
                    },
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis
                )
                Text(
                    "ID: ${dev.id}",
                    style = MaterialTheme.typography.labelSmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis
                )
            }
            if (authError || !dev.isPaired) {
                TextButton(onClick = onRepair) { Text("Pair") }
            }
            IconButton(onClick = onRename) {
                Icon(ClovaIcons.Edit, contentDescription = "Ubah Nama", modifier = Modifier.size(18.dp))
            }
            IconButton(onClick = onDelete) {
                Icon(ClovaIcons.Delete, contentDescription = "Hapus", tint = MaterialTheme.colorScheme.error)
            }
        }
    }
}
