package dev.bryfo.mobile.ui

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Shapes
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.ReadOnlyComposable
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import dev.bryfo.mobile.workspace.AppearanceState

/**
 * Semantic design tokens aligned 1:1 with DESIGN.md and desktop/src/shell/styles.css.
 * Defaults to the `contrast` skin with OLED-friendly dark surfaces and restrained hairline borders.
 */
@Immutable
data class BryfoPalette(
    val isDark: Boolean,
    val skin: String,
    val background: Color,
    val foreground: Color,
    val surface: Color,
    val surfaceSecondary: Color,
    val surfaceTertiary: Color,
    val muted: Color,
    val accent: Color,
    val accentForeground: Color,
    val accentSoft: Color,
    val accentSoftForeground: Color,
    val danger: Color,
    val dangerForeground: Color,
    val dangerSoft: Color,
    val success: Color,
    val successForeground: Color,
    val successSoft: Color,
    val warning: Color,
    val warningForeground: Color,
    val warningSoft: Color,
    val border: Color,
    val separator: Color,
    val fieldBackground: Color,
    val fieldBorder: Color,
    val borderWidth: Dp,
    val cardRadius: Dp,
    val buttonRadius: Dp,
)

private val ContrastLightPalette = BryfoPalette(
    isDark = false,
    skin = "contrast",
    background = Color(0xFFFFFFFF),
    foreground = Color(0xFF09090B),
    surface = Color(0xFFFFFFFF),
    surfaceSecondary = Color(0xFFF4F4F6),
    surfaceTertiary = Color(0xFFE8E8ED),
    muted = Color(0xFF3F3F46),
    accent = Color(0xFF0038A8),
    accentForeground = Color(0xFFFFFFFF),
    accentSoft = Color(0xFFEBF1FC),
    accentSoftForeground = Color(0xFF002B80),
    danger = Color(0xFFA8001A),
    dangerForeground = Color(0xFFFFFFFF),
    dangerSoft = Color(0xFFFDECEF),
    success = Color(0xFF005A2B),
    successForeground = Color(0xFFFFFFFF),
    successSoft = Color(0xFFE7F5ED),
    warning = Color(0xFF7A4100),
    warningForeground = Color(0xFFFFFFFF),
    warningSoft = Color(0xFFFEF3E2),
    border = Color(0xFF18181B),
    separator = Color(0xFFD4D4D8),
    fieldBackground = Color(0xFFFFFFFF),
    fieldBorder = Color(0xFF18181B),
    borderWidth = 1.dp,
    cardRadius = 14.dp,
    buttonRadius = 10.dp,
)

private val ContrastDarkPalette = BryfoPalette(
    isDark = true,
    skin = "contrast",
    background = Color(0xFF09090B),
    foreground = Color(0xFFFFFFFF),
    surface = Color(0xFF111114),
    surfaceSecondary = Color(0xFF18181B),
    surfaceTertiary = Color(0xFF27272A),
    muted = Color(0xFFD4D4D8),
    accent = Color(0xFF7AB8FF),
    accentForeground = Color(0xFF000000),
    accentSoft = Color(0xFF132238),
    accentSoftForeground = Color(0xFFBAE0FF),
    danger = Color(0xFFFF7A8A),
    dangerForeground = Color(0xFF000000),
    dangerSoft = Color(0xFF2F1217),
    success = Color(0xFF4ADE80),
    successForeground = Color(0xFF000000),
    successSoft = Color(0xFF0D2618),
    warning = Color(0xFFFBBF24),
    warningForeground = Color(0xFF000000),
    warningSoft = Color(0xFF2B210B),
    border = Color(0xFF3F3F46),
    separator = Color(0xFF27272A),
    fieldBackground = Color(0xFF09090B),
    fieldBorder = Color(0xFF71717A),
    borderWidth = 1.dp,
    cardRadius = 14.dp,
    buttonRadius = 10.dp,
)

private val DefaultLightPalette = ContrastLightPalette.copy(
    skin = "default",
    background = Color(0xFFF7F7F8),
    foreground = Color(0xFF18181B),
    surface = Color(0xFFFFFFFF),
    surfaceSecondary = Color(0xFFF1F1F3),
    surfaceTertiary = Color(0xFFE9E9EC),
    muted = Color(0xFF52525B),
    accent = Color(0xFF2563EB),
    accentSoft = Color(0xFFEFF6FF),
    accentSoftForeground = Color(0xFF1D4ED8),
    danger = Color(0xFFDC2626),
    success = Color(0xFF15803D),
    warning = Color(0xFF9A3412),
    border = Color(0xFFE4E4E7),
    separator = Color(0xFFE4E4E7),
    fieldBorder = Color(0xFFD4D4D8),
)

private val DefaultDarkPalette = ContrastDarkPalette.copy(
    skin = "default",
    background = Color(0xFF09090B),
    foreground = Color(0xFFFAFAFA),
    surface = Color(0xFF18181B),
    surfaceSecondary = Color(0xFF202024),
    surfaceTertiary = Color(0xFF27272A),
    muted = Color(0xFFA1A1AA),
    accent = Color(0xFF60A5FA),
    accentForeground = Color(0xFF09090B),
    border = Color(0xFF2E2E33),
    fieldBorder = Color(0xFF3F3F46),
)

private val BrutalismLightPalette = ContrastLightPalette.copy(
    skin = "brutalism",
    accent = Color(0xFF18181B),
    accentSoft = Color(0xFFF4F4F0),
    accentSoftForeground = Color(0xFF09090B),
    surfaceSecondary = Color(0xFFF4F4F0),
    border = Color(0xFF27272A),
    fieldBorder = Color(0xFF27272A),
    cardRadius = 0.dp,
    buttonRadius = 0.dp,
)

private val BrutalismDarkPalette = ContrastDarkPalette.copy(
    skin = "brutalism",
    background = Color(0xFF141416),
    surface = Color(0xFF18181B),
    surfaceSecondary = Color(0xFF1F1F23),
    accent = Color(0xFFFAFAFA),
    accentForeground = Color(0xFF09090B),
    accentSoft = Color(0xFF27272A),
    accentSoftForeground = Color(0xFFFAFAFA),
    border = Color(0xFF52525B),
    fieldBorder = Color(0xFF71717A),
    cardRadius = 0.dp,
    buttonRadius = 0.dp,
)

private val MouveLightPalette = DefaultLightPalette.copy(
    skin = "mouve",
    background = Color(0xFFF4F1F8),
    surface = Color(0xFFFAF8FC),
    surfaceSecondary = Color(0xFFEFEBF5),
    surfaceTertiary = Color(0xFFE7E1F0),
    accent = Color(0xFF6D28D9),
    accentSoft = Color(0xFFF3E8FF),
    accentSoftForeground = Color(0xFF5B21B6),
    border = Color(0xFFDDD6E8),
    fieldBorder = Color(0xFFD1C7E0),
)

private val MouveDarkPalette = DefaultDarkPalette.copy(
    skin = "mouve",
    background = Color(0xFF15121B),
    surface = Color(0xFF1E1A26),
    surfaceSecondary = Color(0xFF262130),
    surfaceTertiary = Color(0xFF2E283A),
    accent = Color(0xFFA78BFA),
    accentForeground = Color(0xFF120D1A),
    accentSoft = Color(0xFF2A2040),
    accentSoftForeground = Color(0xFFDDD6FE),
    border = Color(0xFF393247),
    fieldBorder = Color(0xFF473F59),
)

val LocalBryfoColors = staticCompositionLocalOf { ContrastLightPalette }

object BryfoThemeTokens {
    val colors: BryfoPalette
        @Composable
        @ReadOnlyComposable
        get() = LocalBryfoColors.current
}

/**
 * Typography enforcing DESIGN.md's 11sp floor for crisp, readable density.
 */
private val BryfoTypography = Typography(
    headlineSmall = TextStyle(
        fontSize = 22.sp,
        lineHeight = 28.sp,
        fontWeight = FontWeight.SemiBold,
        letterSpacing = (-0.4).sp,
    ),
    titleMedium = TextStyle(
        fontSize = 16.sp,
        lineHeight = 22.sp,
        fontWeight = FontWeight.SemiBold,
        letterSpacing = (-0.2).sp,
    ),
    titleSmall = TextStyle(
        fontSize = 14.sp,
        lineHeight = 20.sp,
        fontWeight = FontWeight.SemiBold,
    ),
    bodyMedium = TextStyle(
        fontSize = 13.sp,
        lineHeight = 19.sp,
        fontWeight = FontWeight.Normal,
    ),
    bodySmall = TextStyle(
        fontSize = 12.sp,
        lineHeight = 17.sp,
        fontWeight = FontWeight.Normal,
    ),
    labelLarge = TextStyle(
        fontSize = 13.sp,
        lineHeight = 18.sp,
        fontWeight = FontWeight.SemiBold,
    ),
    labelMedium = TextStyle(
        fontSize = 12.sp,
        lineHeight = 16.sp,
        fontWeight = FontWeight.Medium,
    ),
    labelSmall = TextStyle(
        fontSize = 11.sp,
        lineHeight = 14.sp,
        fontWeight = FontWeight.Medium,
    ),
)

val TabularMonoStyle = TextStyle(
    fontFamily = FontFamily.Monospace,
    fontFeatureSettings = "tnum",
)

private fun resolvePalette(appearance: AppearanceState): BryfoPalette {
    val dark = appearance.resolvedTheme.equals("dark", ignoreCase = true)
    return when (appearance.skin.lowercase()) {
        "default", "glass" -> if (dark) DefaultDarkPalette else DefaultLightPalette
        "brutalism" -> if (dark) BrutalismDarkPalette else BrutalismLightPalette
        "mouve" -> if (dark) MouveDarkPalette else MouveLightPalette
        else -> if (dark) ContrastDarkPalette else ContrastLightPalette
    }
}

@Composable
fun BryfoMobileTheme(
    appearance: AppearanceState,
    content: @Composable () -> Unit,
) {
    val palette = resolvePalette(appearance)
    val colorScheme = if (palette.isDark) {
        darkColorScheme(
            primary = palette.accent,
            onPrimary = palette.accentForeground,
            primaryContainer = palette.accentSoft,
            onPrimaryContainer = palette.accentSoftForeground,
            secondary = palette.surfaceTertiary,
            onSecondary = palette.foreground,
            background = palette.background,
            onBackground = palette.foreground,
            surface = palette.surface,
            onSurface = palette.foreground,
            surfaceVariant = palette.surfaceSecondary,
            onSurfaceVariant = palette.muted,
            error = palette.danger,
            onError = palette.dangerForeground,
            outline = palette.border,
            outlineVariant = palette.separator,
        )
    } else {
        lightColorScheme(
            primary = palette.accent,
            onPrimary = palette.accentForeground,
            primaryContainer = palette.accentSoft,
            onPrimaryContainer = palette.accentSoftForeground,
            secondary = palette.surfaceTertiary,
            onSecondary = palette.foreground,
            background = palette.background,
            onBackground = palette.foreground,
            surface = palette.surface,
            onSurface = palette.foreground,
            surfaceVariant = palette.surfaceSecondary,
            onSurfaceVariant = palette.muted,
            error = palette.danger,
            onError = palette.dangerForeground,
            outline = palette.border,
            outlineVariant = palette.separator,
        )
    }

    val shapes = Shapes(
        small = RoundedCornerShape(if (palette.cardRadius == 0.dp) 0.dp else 8.dp),
        medium = RoundedCornerShape(palette.buttonRadius),
        large = RoundedCornerShape(palette.cardRadius),
        extraLarge = RoundedCornerShape(if (palette.cardRadius == 0.dp) 0.dp else 18.dp),
    )

    CompositionLocalProvider(LocalBryfoColors provides palette) {
        MaterialTheme(
            colorScheme = colorScheme,
            typography = BryfoTypography,
            shapes = shapes,
            content = content,
        )
    }
}

/**
 * Geometric Bryfo brand mark matching desktop/src/shell/BryfoLogo.tsx.
 */
@Composable
fun BryfoLogoMark(modifier: Modifier = Modifier) {
    Canvas(modifier = modifier) {
        val sx = size.width / 512f
        val sy = size.height / 512f

        drawRoundRect(
            brush = Brush.linearGradient(
                colors = listOf(Color(0xFF11192C), Color(0xFF080B12)),
            ),
            topLeft = androidx.compose.ui.geometry.Offset(24f * sx, 24f * sy),
            size = androidx.compose.ui.geometry.Size(464f * sx, 464f * sy),
            cornerRadius = CornerRadius(112f * sx, 112f * sy),
        )
        drawRoundRect(
            color = Color(0xFF1E293B),
            topLeft = androidx.compose.ui.geometry.Offset(24f * sx, 24f * sy),
            size = androidx.compose.ui.geometry.Size(464f * sx, 464f * sy),
            cornerRadius = CornerRadius(112f * sx, 112f * sy),
            style = Stroke(width = 4f * sx),
        )

        val upper = Path().apply {
            moveTo(130f * sx, 170f * sy)
            lineTo(267f * sx, 110f * sy)
            lineTo(348f * sx, 150f * sy)
            cubicTo(360f * sx, 156f * sy, 366f * sx, 167f * sy, 366f * sx, 181f * sy)
            lineTo(366f * sx, 210f * sy)
            cubicTo(366f * sx, 223f * sy, 358f * sx, 234f * sy, 345f * sx, 240f * sy)
            lineTo(237f * sx, 256f * sy)
            lineTo(130f * sx, 170f * sy)
            close()
        }
        drawPath(
            path = upper,
            brush = Brush.linearGradient(colors = listOf(Color(0xFF1D4ED8), Color(0xFF3B82F6))),
        )

        val topHighlight = Path().apply {
            moveTo(130f * sx, 170f * sy)
            lineTo(267f * sx, 110f * sy)
            lineTo(352f * sx, 152f * sy)
            lineTo(241f * sx, 212f * sy)
            cubicTo(234f * sx, 215.8f * sy, 225.5f * sx, 215.5f * sy, 218.8f * sx, 211.2f * sy)
            lineTo(130f * sx, 170f * sy)
            close()
        }
        drawPath(path = topHighlight, color = Color.White)

        val midWhite = Path().apply {
            moveTo(237f * sx, 256f * sy)
            lineTo(320f * sx, 243f * sy)
            lineTo(368f * sx, 268f * sy)
            cubicTo(377f * sx, 273f * sy, 382f * sx, 282f * sy, 382f * sx, 293f * sy)
            lineTo(382f * sx, 324f * sy)
            lineTo(237f * sx, 256f * sy)
            close()
        }
        drawPath(path = midWhite, color = Color(0xFFF8FAFC))

        val lowerBlue = Path().apply {
            moveTo(237f * sx, 256f * sy)
            lineTo(382f * sx, 324f * sy)
            lineTo(237f * sx, 388f * sy)
            close()
        }
        drawPath(
            path = lowerBlue,
            brush = Brush.linearGradient(colors = listOf(Color(0xFF2563EB), Color(0xFF1D4ED8))),
        )

        val leftWhite = Path().apply {
            moveTo(130f * sx, 170f * sy)
            lineTo(237f * sx, 256f * sy)
            lineTo(130f * sx, 336f * sy)
            close()
        }
        drawPath(path = leftWhite, color = Color.White)

        val bottomShadow = Path().apply {
            moveTo(130f * sx, 336f * sy)
            lineTo(237f * sx, 256f * sy)
            lineTo(237f * sx, 388f * sy)
            close()
        }
        drawPath(
            path = bottomShadow,
            brush = Brush.linearGradient(colors = listOf(Color(0xFFDCE6F7), Color(0xFFF8FAFC))),
        )
    }
}
