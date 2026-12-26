package com.clovagenius.app.network

import android.content.Context
import android.net.wifi.WifiManager
import com.clovagenius.app.model.DiscoveredClova
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import org.json.JSONObject
import java.net.DatagramPacket
import java.net.DatagramSocket
import java.net.InetAddress
import java.net.NetworkInterface
import java.net.SocketTimeoutException

/**
 * Local-first UDP broadcast LAN discovery for multi-device Clova speakers (port 18081).
 */
object ClovaDiscovery {
    private const val DISCOVERY_PORT = 18081
    private const val MAGIC = "CLOVA_DISCOVER_V1"

    suspend fun scanLan(context: Context, timeoutMs: Int = 1800): List<DiscoveredClova> =
        withContext(Dispatchers.IO) {
            val found = LinkedHashMap<String, DiscoveredClova>()
            val wifi = context.applicationContext.getSystemService(Context.WIFI_SERVICE) as? WifiManager
            val lock = runCatching { wifi?.createMulticastLock("clova_discover")?.apply { setReferenceCounted(true); acquire() } }.getOrNull()
            try {
                DatagramSocket().use { socket ->
                    socket.broadcast = true
                    socket.soTimeout = 350
                    val probe = MAGIC.toByteArray(Charsets.UTF_8)

                    val targets = mutableSetOf<InetAddress>()
                    runCatching { targets.add(InetAddress.getByName("255.255.255.255")) }
                    runCatching {
                        val ifaces = NetworkInterface.getNetworkInterfaces()
                        while (ifaces.hasMoreElements()) {
                            val nif = ifaces.nextElement()
                            if (!nif.isUp || nif.isLoopback) continue
                            for (ia in nif.interfaceAddresses) {
                                ia.broadcast?.let { targets.add(it) }
                            }
                        }
                    }

                    // Send 2 quick probes across broadcast addresses for Wi-Fi reliability
                    repeat(2) {
                        for (addr in targets) {
                            runCatching {
                                socket.send(DatagramPacket(probe, probe.size, addr, DISCOVERY_PORT))
                            }
                        }
                        val deadline = System.currentTimeMillis() + (timeoutMs / 2)
                        val buf = ByteArray(1024)
                        while (System.currentTimeMillis() < deadline) {
                            val pkt = DatagramPacket(buf, buf.size)
                            try {
                                socket.receive(pkt)
                                val raw = String(pkt.data, 0, pkt.length, Charsets.UTF_8).trim()
                                val obj = JSONObject(raw)
                                if (obj.optString("proto") != MAGIC) continue
                                val host = pkt.address?.hostAddress ?: continue
                                val devId = obj.optString("device_id", host)
                                val tlsOn = obj.optBoolean("tls", false)
                                val fp = obj.optString("tls_sha256", "")
                                // Stage 7 strict anti-downgrade: ignore spoofed/cleartext non-TLS LAN advertisements
                                if (!tlsOn || fp.length != 64) continue
                                val port = obj.optInt("tls_port", 18443)
                                found[devId] = DiscoveredClova(
                                    deviceId = devId,
                                    name = obj.optString("name", "Clova ON+"),
                                    host = host,
                                    port = port,
                                    model = obj.optString("model", "Clova ON+"),
                                    version = obj.optString("version", ""),
                                    state = obj.optString("state", "STANDBY"),
                                    pairRequired = obj.optBoolean("pair_required", true),
                                    tls = true,
                                    tlsSha256 = fp,
                                    pairWindowActive = obj.optBoolean("pair_window_active", false),
                                    pairWindowRemainingSec = obj.optInt("pair_window_remaining_sec", 0)
                                )
                            } catch (_: SocketTimeoutException) {
                                break
                            } catch (_: Exception) {
                                // ignore malformed UDP packets
                            }
                        }
                    }
                }
            } finally {
                runCatching { if (lock?.isHeld == true) lock.release() }
            }
            found.values.toList()
        }
}
