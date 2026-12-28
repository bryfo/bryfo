package dev.bryfo.mobile.ui

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.graphics.vector.PathParser
import androidx.compose.ui.unit.dp

/**
 * Lightweight Material-style 24dp vector icons used by Bryfo Android that are not
 * included in `androidx.compose.material:material-icons-core`.
 *
 * Replaces `material-icons-extended` to eliminate ~50 MiB of unused icon classes from DEX.
 * All paths follow Apache-2.0 Material Design 24x24 viewport geometry.
 */
object BryfoIcons {

    val ErrorOutline: ImageVector by lazy {
        materialIcon(
            name = "Bryfo.ErrorOutline",
            pathData = "M11,15h2v2h-2zM11,7h2v6h-2z" +
                "M11.99,2C6.47,2 2,6.48 2,12s4.47,10 9.99,10C17.52,22 22,17.52 22,12S17.52,2 11.99,2z" +
                "M12,20c-4.42,0 -8,-3.58 -8,-8s3.58,-8 8,-8 8,3.58 8,8 -3.58,8 -8,8z",
        )
    }

    val Security: ImageVector by lazy {
        materialIcon(
            name = "Bryfo.Security",
            pathData = "M12,1L3,5v6c0,5.55 3.84,10.74 9,12 5.16,-1.26 9,-6.45 9,-12V5l-9,-4z" +
                "M12,11.99h7c-0.53,4.12 -3.28,7.79 -7,8.94V12H5V6.3l7,-3.11v8.8z",
        )
    }

    val Download: ImageVector by lazy {
        materialIcon(
            name = "Bryfo.Download",
            pathData = "M19,9h-4V3H9v6H5l7,7 7,-7z" +
                "M11,5h2v6h1.17L12,13.17 9.83,11H11V5z" +
                "M5,18h14v2H5z",
        )
    }

    val Storage: ImageVector by lazy {
        materialIcon(
            name = "Bryfo.Storage",
            pathData = "M2,20h20v-4H2v4zM4,17h2v2H4v-2z" +
                "M2,4v4h20V4H2zM6,7H4V5h2v2z" +
                "M2,14h20v-4H2v4zM4,11h2v2H4v-2z",
        )
    }

    val Dns: ImageVector by lazy {
        materialIcon(
            name = "Bryfo.Dns",
            pathData = "M19,15v4H5v-4h14m1,-2H4c-0.55,0 -1,0.45 -1,1v6c0,0.55 0.45,1 1,1h16c0.55,0 1,-0.45 1,-1v-6c0,-0.55 -0.45,-1 -1,-1z" +
                "M7,18.5c-0.82,0 -1.5,-0.67 -1.5,-1.5s0.68,-1.5 1.5,-1.5 1.5,0.67 1.5,1.5 -0.67,1.5 -1.5,1.5z" +
                "M19,5v4H5V5h14m1,-2H4c-0.55,0 -1,0.45 -1,1v6c0,0.55 0.45,1 1,1h16c0.55,0 1,-0.45 1,-1V4c0,-0.55 -0.45,-1 -1,-1z" +
                "M7,8.5c-0.82,0 -1.5,-0.67 -1.5,-1.5S6.18,5.5 7,5.5s1.5,0.68 1.5,1.5S7.83,8.5 7,8.5z",
        )
    }

    val Cloud: ImageVector by lazy {
        materialIcon(
            name = "Bryfo.Cloud",
            pathData = "M19.35,10.04C18.67,6.59 15.64,4 12,4 9.11,4 6.6,5.64 5.35,8.04 2.34,8.36 0,10.91 0,14c0,3.31 2.69,6 6,6h13c2.76,0 5,-2.24 5,-5 0,-2.64 -2.05,-4.78 -4.65,-4.96z" +
                "M19,18H6c-2.21,0 -4,-1.79 -4,-4 0,-2.05 1.53,-3.76 3.56,-3.97l1.07,-0.11 0.5,-0.95C8.08,7.14 9.94,6 12,6c2.62,0 4.88,1.86 5.39,4.43l0.3,1.5 1.53,0.11c1.56,0.1 2.78,1.41 2.78,2.96 0,1.65 -1.35,3 -3,3z",
        )
    }

    val Shield: ImageVector by lazy {
        materialIcon(
            name = "Bryfo.Shield",
            pathData = "M12,2L4,5v6.09c0,5.05 3.41,9.76 8,10.91 4.59,-1.15 8,-5.86 8,-10.91V5l-8,-3z" +
                "M18,11.09c0,4 -2.55,7.7 -6,8.83 -3.45,-1.13 -6,-4.82 -6,-8.83V6.31l6,-2.12 6,2.12v4.78z",
        )
    }

    val Language: ImageVector by lazy {
        materialIcon(
            name = "Bryfo.Language",
            pathData = "M11.99,2C6.47,2 2,6.48 2,12s4.47,10 9.99,10C17.52,22 22,17.52 22,12S17.52,2 11.99,2z" +
                "M18.92,8h-2.95c-0.32,-1.25 -0.78,-2.45 -1.38,-3.56 1.84,0.63 3.37,1.91 4.33,3.56z" +
                "M12,4.04c0.83,1.2 1.48,2.53 1.91,3.96h-3.82c0.43,-1.43 1.08,-2.76 1.91,-3.96z" +
                "M4.26,14C4.1,13.36 4,12.69 4,12s0.1,-1.36 0.26,-2h3.38c-0.08,0.66 -0.14,1.32 -0.14,2s0.06,1.34 0.14,2H4.26z" +
                "M5.08,16h2.95c0.32,1.25 0.78,2.45 1.38,3.56 -1.84,-0.63 -3.37,-1.9 -4.33,-3.56z" +
                "M8.03,8H5.08c0.96,-1.66 2.49,-2.93 4.33,-3.56C8.81,5.55 8.35,6.75 8.03,8z" +
                "M12,19.96c-0.83,-1.2 -1.48,-2.53 -1.91,-3.96h3.82c-0.43,1.43 -1.08,2.76 -1.91,3.96z" +
                "M14.34,14H9.66c-0.09,-0.66 -0.16,-1.32 -0.16,-2s0.07,-1.35 0.16,-2h4.68c0.09,0.65 0.16,1.32 0.16,2s-0.07,1.34 -0.16,2z" +
                "M14.59,19.56c0.6,-1.11 1.06,-2.31 1.38,-3.56h2.95c-0.96,1.65 -2.49,2.93 -4.33,3.56z" +
                "M16.36,14c0.08,-0.66 0.14,-1.32 0.14,-2s-0.06,-1.34 -0.14,-2h3.38c0.16,0.64 0.26,1.31 0.26,2s-0.1,1.36 -0.26,2h-3.38z",
        )
    }

    val ExpandMore: ImageVector by lazy {
        materialIcon(
            name = "Bryfo.ExpandMore",
            pathData = "M15.88,9.29L12,13.17 8.12,9.29c-0.39,-0.39 -1.02,-0.39 -1.41,0 -0.39,0.39 -0.39,1.02 0,1.41l4.59,4.59c0.39,0.39 1.02,0.39 1.41,0l4.59,-4.59c0.39,-0.39 0.39,-1.02 0,-1.41 -0.39,-0.38 -1.03,-0.39 -1.42,0z",
        )
    }

    val Sync: ImageVector by lazy {
        materialIcon(
            name = "Bryfo.Sync",
            pathData = "M12,4V1L8,5l4,4V6c3.31,0 6,2.69 6,6 0,1.01 -0.25,1.97 -0.7,2.8l1.46,1.46C19.54,15.03 20,13.57 20,12c0,-4.42 -3.58,-8 -8,-8z" +
                "M12,18c-3.31,0 -6,-2.69 -6,-6 0,-1.01 0.25,-1.97 0.7,-2.8L5.24,7.74C4.46,8.97 4,10.43 4,12c0,4.42 3.58,8 8,8v3l4,-4 -4,-4v3z",
        )
    }

    val DeleteOutline: ImageVector by lazy {
        materialIcon(
            name = "Bryfo.DeleteOutline",
            pathData = "M6,19c0,1.1 0.9,2 2,2h8c1.1,0 2,-0.9 2,-2V7H6v12z" +
                "M8,9h8v10H8V9z" +
                "M15.5,4l-1,-1h-5l-1,1H5v2h14V4h-3.5z",
        )
    }

    val Terminal: ImageVector by lazy {
        materialIcon(
            name = "Bryfo.Terminal",
            pathData = "M20,4H4C2.89,4 2,4.9 2,6v12c0,1.1 0.89,2 2,2h16c1.1,0 2,-0.9 2,-2V6C22,4.9 21.11,4 20,4z" +
                "M20,18H4V8h16V18z" +
                "M18,17h-6v-2h6V17z" +
                "M7.5,17l-1.41,-1.41L8.67,13l-2.59,-2.59L7.5,9l4,4L7.5,17z",
        )
    }

    val ContentCopy: ImageVector by lazy {
        materialIcon(
            name = "Bryfo.ContentCopy",
            pathData = "M16,1H4c-1.1,0 -2,0.9 -2,2v14h2V3h12V1z" +
                "M19,5H8c-1.1,0 -2,0.9 -2,2v14c0,1.1 0.9,2 2,2h11c1.1,0 2,-0.9 2,-2V7c0,-1.1 -0.9,-2 -2,-2z" +
                "M19,21H8V7h11v14z",
        )
    }

    private fun materialIcon(name: String, pathData: String): ImageVector {
        return ImageVector.Builder(
            name = name,
            defaultWidth = 24.dp,
            defaultHeight = 24.dp,
            viewportWidth = 24f,
            viewportHeight = 24f,
        ).addPath(
            pathData = PathParser().parsePathString(pathData).toNodes(),
            fill = SolidColor(Color.Black),
        ).build()
    }
}
