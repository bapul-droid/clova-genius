package com.clovagenius.app

import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.clovagenius.app.ui.ClovaController
import com.clovagenius.app.ui.screens.*
import com.clovagenius.app.ui.theme.ClovaGeniusTheme
import com.clovagenius.app.ui.theme.ClovaIcons

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        setContent {
            val scope = rememberCoroutineScope()
            val ctrl = remember { ClovaController(applicationContext, scope) }
            ClovaGeniusTheme(themeMode = ctrl.themeMode) {
                ClovaGeniusRoot(ctrl)
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun ClovaGeniusRoot(ctrl: ClovaController) {
    var tab by remember { mutableIntStateOf(if (ctrl.devices.isEmpty()) 3 else 0) }
    var switchMenuExpanded by remember { mutableStateOf(false) }
    val snackbarHostState = remember { SnackbarHostState() }

    LaunchedEffect(ctrl.message) {
        val m = ctrl.message
        if (!m.isNullOrBlank()) {
            snackbarHostState.showSnackbar(m)
            ctrl.clearMessage()
        }
    }

    Scaffold(
        snackbarHost = { SnackbarHost(snackbarHostState) },
        topBar = {
            TopAppBar(
                title = {
                    Box {
                        val dotColor = when {
                            ctrl.activeDevice == null -> Color(0xFF94A3B8)
                            ctrl.status.authError -> Color(0xFFF59E0B)
                            ctrl.status.online -> Color(0xFF22C55E)
                            else -> Color(0xFFEF4444)
                        }
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                            modifier = Modifier
                                .clip(RoundedCornerShape(10.dp))
                                .clickable {
                                    if (ctrl.devices.isEmpty()) {
                                        tab = 3
                                    } else {
                                        switchMenuExpanded = true
                                    }
                                }
                                .padding(horizontal = 4.dp, vertical = 2.dp)
                        ) {
                            Box(Modifier.size(10.dp).clip(CircleShape).background(dotColor))
                            Column(Modifier.weight(1f, fill = false)) {
                                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                                    Text(
                                        ctrl.activeDevice?.name ?: "Clova Genius",
                                        style = MaterialTheme.typography.titleMedium,
                                        fontWeight = FontWeight.Bold,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis
                                    )
                                    if (ctrl.devices.isNotEmpty()) {
                                        Icon(
                                            ClovaIcons.ChevronDown,
                                            contentDescription = "Ganti perangkat",
                                            modifier = Modifier.size(18.dp),
                                            tint = MaterialTheme.colorScheme.onSurfaceVariant
                                        )
                                    }
                                }
                                Text(
                                    ctrl.activeDevice?.let { "${it.host} • ${if (ctrl.devices.size > 1) "${ctrl.devices.size} perangkat" else "TLS Pinned"}" }
                                        ?: "Belum terhubung — ketuk untuk pairing",
                                    style = MaterialTheme.typography.labelSmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis
                                )
                            }
                        }

                        DropdownMenu(
                            expanded = switchMenuExpanded,
                            onDismissRequest = { switchMenuExpanded = false }
                        ) {
                            ctrl.devices.forEach { dev ->
                                val isCurrent = dev.id == ctrl.activeDevice?.id
                                val devOnline = ctrl.deviceOnlineMap[dev.id] ?: (isCurrent && ctrl.status.online)
                                DropdownMenuItem(
                                    text = {
                                        Column {
                                            Text(
                                                dev.name,
                                                fontWeight = if (isCurrent) FontWeight.Bold else FontWeight.Medium,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis
                                            )
                                            Text(
                                                "${dev.host}:${dev.port} • ${if (dev.useTls) "TLS" else "HTTP"} • ${if (devOnline) "Online" else "Offline"}",
                                                style = MaterialTheme.typography.labelSmall,
                                                color = MaterialTheme.colorScheme.onSurfaceVariant
                                            )
                                        }
                                    },
                                    leadingIcon = {
                                        Box(
                                            Modifier.size(10.dp).clip(CircleShape).background(
                                                if (devOnline) Color(0xFF22C55E) else Color(0xFF94A3B8)
                                            )
                                        )
                                    },
                                    trailingIcon = if (isCurrent) {
                                        { Icon(ClovaIcons.Check, contentDescription = "Aktif", modifier = Modifier.size(18.dp), tint = MaterialTheme.colorScheme.primary) }
                                    } else null,
                                    onClick = {
                                        switchMenuExpanded = false
                                        ctrl.selectDevice(dev.id)
                                    }
                                )
                            }
                            HorizontalDivider()
                            DropdownMenuItem(
                                text = { Text("Kelola Perangkat...", color = MaterialTheme.colorScheme.primary) },
                                onClick = {
                                    switchMenuExpanded = false
                                    tab = 3
                                }
                            )
                        }
                    }
                },
                actions = {
                    IconButton(onClick = { ctrl.refreshNow() }) {
                        Icon(ClovaIcons.Refresh, contentDescription = "Refresh")
                    }
                }
            )
        },
        bottomBar = {
            NavigationBar {
                NavigationBarItem(
                    selected = tab == 0,
                    onClick = { tab = 0 },
                    icon = { Icon(ClovaIcons.MusicNote, contentDescription = "Putar") },
                    label = { Text("Putar") }
                )
                NavigationBarItem(
                    selected = tab == 1,
                    onClick = { tab = 1 },
                    icon = { Icon(ClovaIcons.Library, contentDescription = "Pustaka") },
                    label = { Text("Pustaka", maxLines = 1) }
                )
                NavigationBarItem(
                    selected = tab == 5,
                    onClick = { tab = 5 },
                    icon = { Icon(ClovaIcons.SmartHub, contentDescription = "Layanan") },
                    label = { Text("Layanan", maxLines = 1) }
                )
                NavigationBarItem(
                    selected = tab == 2,
                    onClick = { tab = 2 },
                    icon = { Icon(ClovaIcons.Equalizer, contentDescription = "Studio") },
                    label = { Text("Studio", maxLines = 1) }
                )
                NavigationBarItem(
                    selected = tab == 3,
                    onClick = { tab = 3 },
                    icon = { Icon(ClovaIcons.Speaker, contentDescription = "Perangkat") },
                    label = { Text("Perangkat", maxLines = 1) }
                )
                NavigationBarItem(
                    selected = tab == 4,
                    onClick = { tab = 4 },
                    icon = { Icon(ClovaIcons.Settings, contentDescription = "Setelan") },
                    label = { Text("Setelan", maxLines = 1) }
                )
            }
        }
    ) { padding ->
        Box(
            Modifier
                .fillMaxSize()
                .padding(padding)
                .consumeWindowInsets(padding)
                .imePadding()
        ) {
            when (tab) {
                0 -> NowPlayingScreen(ctrl)
                1 -> LibraryScreen(ctrl)
                2 -> AudioStudioScreen(ctrl)
                3 -> DevicesScreen(ctrl)
                4 -> SettingsScreen(ctrl)
                5 -> SmartHubScreen(ctrl)
            }
        }
    }
}
