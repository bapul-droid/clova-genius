package com.clovagenius.app.data

import android.content.Context
import com.clovagenius.app.model.AppThemeMode
import com.clovagenius.app.model.ClovaDevice
import org.json.JSONArray
import org.json.JSONObject

/**
 * Local-first persistent store for multi-device Clova registry & unique per-device tokens.
 * Stores strictly per-device Local API tokens (never Xiaozhi cloud/Wi-Fi credentials).
 */
class DeviceStore(context: Context) {
    private val prefs = context.getSharedPreferences("clova_genius_local_v1", Context.MODE_PRIVATE)

    fun loadDevices(): List<ClovaDevice> {
        val raw = prefs.getString(KEY_DEVICES, "[]") ?: "[]"
        val out = mutableListOf<ClovaDevice>()
        runCatching {
            val arr = JSONArray(raw)
            for (i in 0 until arr.length()) {
                val o = arr.getJSONObject(i)
                out.add(
                    ClovaDevice(
                        id = o.optString("id"),
                        name = o.optString("name", "Clova ON+"),
                        host = o.optString("host"),
                        port = o.optInt("port", 18080),
                        useTls = o.optBoolean("use_tls", false),
                        tlsSha256 = o.optString("tls_sha256", ""),
                        token = o.optString("token"),
                        tokenId = o.optString("token_id"),
                        model = o.optString("model", "Clova ON+"),
                        firmware = o.optString("firmware"),
                        addedAt = o.optLong("added_at", 0L)
                    )
                )
            }
        }
        return out
    }

    fun saveDevices(devices: List<ClovaDevice>) {
        val arr = JSONArray()
        for (d in devices) {
            arr.put(
                JSONObject().apply {
                    put("id", d.id)
                    put("name", d.name)
                    put("host", d.host)
                    put("port", d.port)
                    put("use_tls", d.useTls)
                    put("tls_sha256", d.tlsSha256)
                    put("token", d.token)
                    put("token_id", d.tokenId)
                    put("model", d.model)
                    put("firmware", d.firmware)
                    put("added_at", d.addedAt)
                }
            )
        }
        prefs.edit().putString(KEY_DEVICES, arr.toString()).apply()
    }

    fun loadActiveDeviceId(): String = prefs.getString(KEY_ACTIVE_ID, "") ?: ""

    fun saveActiveDeviceId(id: String) {
        prefs.edit().putString(KEY_ACTIVE_ID, id).apply()
    }

    fun loadThemeMode(): AppThemeMode = AppThemeMode.fromId(prefs.getString(KEY_THEME, "system"))

    fun saveThemeMode(mode: AppThemeMode) {
        prefs.edit().putString(KEY_THEME, mode.id).apply()
    }

    companion object {
        private const val KEY_DEVICES = "devices_json"
        private const val KEY_ACTIVE_ID = "active_device_id"
        private const val KEY_THEME = "theme_mode"
    }
}
