package com.clovagenius.app.ui.theme

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color
import com.clovagenius.app.model.AppThemeMode

private val ClovaDarkScheme = darkColorScheme(
    primary = Color(0xFF4FD1C5),
    onPrimary = Color(0xFF00201E),
    primaryContainer = Color(0xFF0A4F4A),
    onPrimaryContainer = Color(0xFFA7F3EC),
    secondary = Color(0xFF818CF8),
    onSecondary = Color(0xFF0E1342),
    secondaryContainer = Color(0xFF2B316B),
    onSecondaryContainer = Color(0xFFDDE1FF),
    tertiary = Color(0xFFF59E0B),
    background = Color(0xFF0B1018),
    onBackground = Color(0xFFE6ECF5),
    surface = Color(0xFF121926),
    onSurface = Color(0xFFE6ECF5),
    surfaceVariant = Color(0xFF1B2436),
    onSurfaceVariant = Color(0xFF9AA8C0),
    outline = Color(0xFF334155),
    error = Color(0xFFF87171)
)

private val ClovaLightScheme = lightColorScheme(
    primary = Color(0xFF0D9488),
    onPrimary = Color(0xFFFFFFFF),
    primaryContainer = Color(0xFFCCFBF1),
    onPrimaryContainer = Color(0xFF0F3D39),
    secondary = Color(0xFF4F46E5),
    onSecondary = Color(0xFFFFFFFF),
    secondaryContainer = Color(0xFFE0E7FF),
    onSecondaryContainer = Color(0xFF1E1B4B),
    tertiary = Color(0xFFD97706),
    background = Color(0xFFF5F7FB),
    onBackground = Color(0xFF0F172A),
    surface = Color(0xFFFFFFFF),
    onSurface = Color(0xFF0F172A),
    surfaceVariant = Color(0xFFE8EEF6),
    onSurfaceVariant = Color(0xFF475569),
    outline = Color(0xFFCBD5E1),
    error = Color(0xFFDC2626)
)

@Composable
fun ClovaGeniusTheme(
    themeMode: AppThemeMode,
    content: @Composable () -> Unit
) {
    val dark = when (themeMode) {
        AppThemeMode.DARK -> true
        AppThemeMode.LIGHT -> false
        AppThemeMode.SYSTEM -> isSystemInDarkTheme()
    }
    MaterialTheme(
        colorScheme = if (dark) ClovaDarkScheme else ClovaLightScheme,
        content = content
    )
}
