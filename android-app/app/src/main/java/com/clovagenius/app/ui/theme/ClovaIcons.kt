package com.clovagenius.app.ui.theme

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.PathFillType
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.graphics.vector.path
import androidx.compose.ui.unit.dp

/**
 * Self-contained crisp 24dp Material vector icons (zero extra Gradle dependencies).
 */
object ClovaIcons {
    private fun vec(name: String, block: ImageVector.Builder.() -> Unit): ImageVector =
        ImageVector.Builder(name, 24.dp, 24.dp, 24f, 24f).apply(block).build()

    val Play = vec("Play") {
        path(fill = SolidColor(Color.Black)) {
            moveTo(8f, 5f); lineTo(19f, 12f); lineTo(8f, 19f); close()
        }
    }
    val Pause = vec("Pause") {
        path(fill = SolidColor(Color.Black)) {
            moveTo(6f, 5f); lineTo(10f, 5f); lineTo(10f, 19f); lineTo(6f, 19f); close()
            moveTo(14f, 5f); lineTo(18f, 5f); lineTo(18f, 19f); lineTo(14f, 19f); close()
        }
    }
    val Stop = vec("Stop") {
        path(fill = SolidColor(Color.Black)) {
            moveTo(6f, 6f); lineTo(18f, 6f); lineTo(18f, 18f); lineTo(6f, 18f); close()
        }
    }
    val SkipNext = vec("SkipNext") {
        path(fill = SolidColor(Color.Black)) {
            moveTo(6f, 18f); lineTo(14.5f, 12f); lineTo(6f, 6f); close()
            moveTo(16f, 6f); lineTo(18f, 6f); lineTo(18f, 18f); lineTo(16f, 18f); close()
        }
    }
    val SkipPrev = vec("SkipPrev") {
        path(fill = SolidColor(Color.Black)) {
            moveTo(6f, 6f); lineTo(8f, 6f); lineTo(8f, 18f); lineTo(6f, 18f); close()
            moveTo(9.5f, 12f); lineTo(18f, 18f); lineTo(18f, 6f); close()
        }
    }
    val HeartFilled = vec("HeartFilled") {
        path(fill = SolidColor(Color.Black)) {
            moveTo(12f, 21.35f)
            lineTo(10.55f, 20.03f)
            curveTo(5.4f, 15.36f, 2f, 12.28f, 2f, 8.5f)
            curveTo(2f, 5.42f, 4.42f, 3f, 7.5f, 3f)
            curveTo(9.24f, 3f, 10.91f, 3.81f, 12f, 5.09f)
            curveTo(13.09f, 3.81f, 14.76f, 3f, 16.5f, 3f)
            curveTo(19.58f, 3f, 22f, 5.42f, 22f, 8.5f)
            curveTo(22f, 12.28f, 18.6f, 15.36f, 13.45f, 20.04f)
            close()
        }
    }
    val HeartOutline = vec("HeartOutline") {
        path(fill = SolidColor(Color.Black), pathFillType = PathFillType.EvenOdd) {
            moveTo(16.5f, 3f)
            curveTo(14.76f, 3f, 13.09f, 3.81f, 12f, 5.09f)
            curveTo(10.91f, 3.81f, 9.24f, 3f, 7.5f, 3f)
            curveTo(4.42f, 3f, 2f, 5.42f, 2f, 8.5f)
            curveTo(2f, 12.28f, 5.4f, 15.36f, 10.55f, 20.04f)
            lineTo(12f, 21.35f)
            lineTo(13.45f, 20.03f)
            curveTo(18.6f, 15.36f, 22f, 12.28f, 22f, 8.5f)
            curveTo(22f, 5.42f, 19.58f, 3f, 16.5f, 3f)
            close()
            moveTo(12.1f, 18.55f)
            lineTo(12f, 18.65f)
            lineTo(11.9f, 18.55f)
            curveTo(7.14f, 14.24f, 4f, 11.39f, 4f, 8.5f)
            curveTo(4f, 6.5f, 5.5f, 5f, 7.5f, 5f)
            curveTo(9.04f, 5f, 10.54f, 5.99f, 11.07f, 7.36f)
            lineTo(12.94f, 7.36f)
            curveTo(13.46f, 5.99f, 14.96f, 5f, 16.5f, 5f)
            curveTo(18.5f, 5f, 20f, 6.5f, 20f, 8.5f)
            curveTo(20f, 11.39f, 16.86f, 14.24f, 12.1f, 18.55f)
            close()
        }
    }
    val MusicNote = vec("MusicNote") {
        path(fill = SolidColor(Color.Black)) {
            moveTo(12f, 3f); lineTo(12f, 13.55f)
            curveTo(11.41f, 13.21f, 10.73f, 13f, 10f, 13f)
            curveTo(7.79f, 13f, 6f, 14.79f, 6f, 17f)
            curveTo(6f, 19.21f, 7.79f, 21f, 10f, 21f)
            curveTo(12.21f, 21f, 14f, 19.21f, 14f, 17f)
            lineTo(14f, 7f); lineTo(18f, 7f); lineTo(18f, 3f); close()
        }
    }
    val Library = vec("Library") {
        path(fill = SolidColor(Color.Black)) {
            moveTo(4f, 6f); lineTo(2f, 6f); lineTo(2f, 20f); lineTo(16f, 20f); lineTo(16f, 18f); lineTo(4f, 18f); close()
            moveTo(6f, 2f); lineTo(22f, 2f); lineTo(22f, 16f); lineTo(6f, 16f); close()
        }
    }
    val Equalizer = vec("Equalizer") {
        path(fill = SolidColor(Color.Black)) {
            moveTo(4f, 10f); lineTo(8f, 10f); lineTo(8f, 20f); lineTo(4f, 20f); close()
            moveTo(10f, 4f); lineTo(14f, 4f); lineTo(14f, 20f); lineTo(10f, 20f); close()
            moveTo(16f, 13f); lineTo(20f, 13f); lineTo(20f, 20f); lineTo(16f, 20f); close()
        }
    }
    val Speaker = vec("Speaker") {
        path(fill = SolidColor(Color.Black), pathFillType = PathFillType.EvenOdd) {
            moveTo(6f, 2f); lineTo(18f, 2f); lineTo(18f, 22f); lineTo(6f, 22f); close()
            moveTo(12f, 5f); curveTo(13.1f, 5f, 14f, 5.9f, 14f, 7f); curveTo(14f, 8.1f, 13.1f, 9f, 12f, 9f); curveTo(10.9f, 9f, 10f, 8.1f, 10f, 7f); curveTo(10f, 5.9f, 10.9f, 5f, 12f, 5f); close()
            moveTo(12f, 11f); curveTo(14.21f, 11f, 16f, 12.79f, 16f, 15f); curveTo(16f, 17.21f, 14.21f, 19f, 12f, 19f); curveTo(9.79f, 19f, 8f, 17.21f, 8f, 15f); curveTo(8f, 12.79f, 9.79f, 11f, 12f, 11f); close()
        }
    }
    val Settings = vec("Settings") {
        path(fill = SolidColor(Color.Black), pathFillType = PathFillType.EvenOdd) {
            moveTo(12f, 2f); lineTo(14.5f, 4.5f); lineTo(18f, 4.5f); lineTo(18.5f, 8f); lineTo(21.5f, 10f); lineTo(20f, 13.5f); lineTo(21.5f, 17f); lineTo(18f, 18f); lineTo(16f, 21f); lineTo(12f, 20f); lineTo(8f, 21f); lineTo(6f, 18f); lineTo(2.5f, 17f); lineTo(4f, 13.5f); lineTo(2.5f, 10f); lineTo(5.5f, 8f); lineTo(6f, 4.5f); lineTo(9.5f, 4.5f); close()
            moveTo(12f, 8.5f); curveTo(13.93f, 8.5f, 15.5f, 10.07f, 15.5f, 12f); curveTo(15.5f, 13.93f, 13.93f, 15.5f, 12f, 15.5f); curveTo(10.07f, 15.5f, 8.5f, 13.93f, 8.5f, 12f); curveTo(8.5f, 10.07f, 10.07f, 8.5f, 12f, 8.5f); close()
        }
    }
    val Search = vec("Search") {
        path(fill = SolidColor(Color.Black), pathFillType = PathFillType.EvenOdd) {
            moveTo(15.5f, 14f); lineTo(14.71f, 14f); lineTo(14.43f, 13.73f)
            curveTo(15.41f, 12.59f, 16f, 11.11f, 16f, 9.5f)
            curveTo(16f, 5.91f, 13.09f, 3f, 9.5f, 3f)
            curveTo(5.91f, 3f, 3f, 5.91f, 3f, 9.5f)
            curveTo(3f, 13.09f, 5.91f, 16f, 9.5f, 16f)
            curveTo(11.11f, 16f, 12.59f, 15.41f, 13.73f, 14.43f)
            lineTo(14f, 14.71f); lineTo(14f, 15.5f); lineTo(19f, 20.49f); lineTo(20.49f, 19f); close()
            moveTo(9.5f, 14f); curveTo(7.01f, 14f, 5f, 11.99f, 5f, 9.5f); curveTo(5f, 7.01f, 7.01f, 5f, 9.5f, 5f); curveTo(11.99f, 5f, 14f, 7.01f, 14f, 9.5f); curveTo(14f, 11.99f, 11.99f, 14f, 9.5f, 14f); close()
        }
    }
    val Add = vec("Add") {
        path(fill = SolidColor(Color.Black)) {
            moveTo(11f, 5f); lineTo(13f, 5f); lineTo(13f, 11f); lineTo(19f, 11f); lineTo(19f, 13f); lineTo(13f, 13f); lineTo(13f, 19f); lineTo(11f, 19f); lineTo(11f, 13f); lineTo(5f, 13f); lineTo(5f, 11f); lineTo(11f, 11f); close()
        }
    }
    val Delete = vec("Delete") {
        path(fill = SolidColor(Color.Black)) {
            moveTo(6f, 19f); curveTo(6f, 20.1f, 6.9f, 21f, 8f, 21f); lineTo(16f, 21f); curveTo(17.1f, 21f, 18f, 20.1f, 18f, 19f); lineTo(18f, 7f); lineTo(6f, 7f); close()
            moveTo(19f, 4f); lineTo(15.5f, 4f); lineTo(14.5f, 3f); lineTo(9.5f, 3f); lineTo(8.5f, 4f); lineTo(5f, 4f); lineTo(5f, 6f); lineTo(19f, 6f); close()
        }
    }
    val Refresh = vec("Refresh") {
        path(fill = SolidColor(Color.Black)) {
            moveTo(17.65f, 6.35f)
            curveTo(16.2f, 4.9f, 14.21f, 4f, 12f, 4f)
            curveTo(7.58f, 4f, 4.01f, 7.58f, 4.01f, 12f)
            curveTo(4.01f, 16.42f, 7.58f, 20f, 12f, 20f)
            curveTo(15.73f, 20f, 18.84f, 17.45f, 19.73f, 14f)
            lineTo(17.65f, 14f)
            curveTo(16.83f, 16.33f, 14.61f, 18f, 12f, 18f)
            curveTo(8.69f, 18f, 6f, 15.31f, 6f, 12f)
            curveTo(6f, 8.69f, 8.69f, 6f, 12f, 6f)
            curveTo(13.66f, 6f, 15.14f, 6.69f, 16.22f, 7.78f)
            lineTo(13f, 11f); lineTo(20f, 11f); lineTo(20f, 4f); close()
        }
    }
    val SmartHub = vec("SmartHub") {
        path(fill = SolidColor(Color.Black)) {
            moveTo(3f, 3f); lineTo(11f, 3f); lineTo(11f, 11f); lineTo(3f, 11f); close()
            moveTo(13f, 3f); lineTo(21f, 3f); lineTo(21f, 11f); lineTo(13f, 11f); close()
            moveTo(3f, 13f); lineTo(11f, 13f); lineTo(11f, 21f); lineTo(3f, 21f); close()
            moveTo(13f, 13f); lineTo(21f, 13f); lineTo(21f, 21f); lineTo(13f, 21f); close()
        }
    }
    val Edit = vec("Edit") {
        path(fill = SolidColor(Color.Black)) {
            moveTo(3f, 17.25f); lineTo(3f, 21f); lineTo(6.75f, 21f)
            lineTo(17.81f, 9.94f); lineTo(14.06f, 6.19f); close()
            moveTo(20.71f, 7.04f)
            curveTo(21.1f, 6.65f, 21.1f, 6.02f, 20.71f, 5.63f)
            lineTo(18.37f, 3.29f)
            curveTo(17.98f, 2.9f, 17.35f, 2.9f, 16.96f, 3.29f)
            lineTo(15.13f, 5.12f); lineTo(18.88f, 8.87f); close()
        }
    }
    val DragHandle = vec("DragHandle") {
        path(fill = SolidColor(Color.Black)) {
            moveTo(4f, 8f); lineTo(20f, 8f); lineTo(20f, 10f); lineTo(4f, 10f); close()
            moveTo(4f, 14f); lineTo(20f, 14f); lineTo(20f, 16f); lineTo(4f, 16f); close()
        }
    }
    val ChevronDown = vec("ChevronDown") {
        path(fill = SolidColor(Color.Black)) {
            moveTo(7.41f, 8.59f); lineTo(12f, 13.17f); lineTo(16.59f, 8.59f)
            lineTo(18f, 10f); lineTo(12f, 16f); lineTo(6f, 10f); close()
        }
    }
    val Check = vec("Check") {
        path(fill = SolidColor(Color.Black)) {
            moveTo(9f, 16.17f); lineTo(4.83f, 12f); lineTo(3.41f, 13.41f)
            lineTo(9f, 19f); lineTo(21f, 7f); lineTo(19.59f, 5.59f); close()
        }
    }
}
