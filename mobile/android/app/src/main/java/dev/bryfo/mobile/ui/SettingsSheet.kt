package dev.bryfo.mobile.ui

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.os.Build
import android.provider.Settings
import android.widget.Toast
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.ContentCopy
import androidx.compose.material.icons.outlined.DeleteOutline
import androidx.compose.material.icons.outlined.Notifications
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.Security
import androidx.compose.material.icons.outlined.Sync
import androidx.compose.material.icons.outlined.Terminal
import androidx.compose.material.icons.rounded.Close
import androidx.compose.material.icons.rounded.ExpandMore
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.SwitchDefaults
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import dev.bryfo.mobile.BuildConfig
import dev.bryfo.mobile.workspace.AndroidSettings
import dev.bryfo.mobile.workspace.TrustedCertPin
import kotlinx.coroutines.launch

private val SYNC_INTERVAL_OPTIONS = listOf(15, 30, 60, 0)

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun SettingsSheet(
    strings: BryfoStrings,
    settings: AndroidSettings,
    trustedCerts: List<TrustedCertPin>,
    recentLogs: () -> List<String>,
    hasLocalWorkspace: Boolean,
    onDismiss: () -> Unit,
    onUpdateSyncSettings: suspend (intervalMinutes: Int, wifiOnly: Boolean) -> Unit,
    onSyncNow: suspend () -> Int,
    onRequestNotificationPermission: () -> Unit,
    onRemoveTrustedCert: suspend (hostPort: String) -> Unit,
    onRerunOnboarding: () -> Unit,
) {
    val colors = BryfoThemeTokens.colors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)

    var syncingNow by remember { mutableStateOf(false) }
    var syncMessage by remember { mutableStateOf<Pair<Boolean, String>?>(null) }
    var logsExpanded by remember { mutableStateOf(false) }
    var logSnapshot by remember { mutableStateOf<List<String>>(emptyList()) }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = sheetState,
        containerColor = colors.surface,
        contentColor = colors.foreground,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 18.dp)
                .padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            // Header
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.Top,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Column(modifier = Modifier.weight(1f)) {
                    Text(
                        text = strings.settingsTitle,
                        style = MaterialTheme.typography.titleMedium,
                        color = colors.foreground,
                    )
                    Spacer(modifier = Modifier.height(2.dp))
                    Text(
                        text = strings.settingsSubtitle,
                        style = MaterialTheme.typography.bodySmall,
                        color = colors.muted,
                    )
                }
                IconButton(onClick = onDismiss) {
                    Icon(
                        imageVector = Icons.Rounded.Close,
                        contentDescription = strings.close,
                        tint = colors.muted,
                    )
                }
            }

            // Section 1: Background Sync
            SettingsSectionCard(
                icon = Icons.Outlined.Sync,
                title = strings.bgSyncSection,
            ) {
                Text(
                    text = strings.bgSyncIntervalLabel,
                    style = MaterialTheme.typography.labelSmall,
                    color = colors.muted,
                )
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    SYNC_INTERVAL_OPTIONS.forEach { mins ->
                        val selected = settings.syncIntervalMinutes == mins
                        val label = if (mins == 0) strings.bgSyncOff else strings.bgSyncMinutes(mins)
                        Surface(
                            modifier = Modifier
                                .clip(RoundedCornerShape(colors.buttonRadius))
                                .clickable {
                                    scope.launch {
                                        onUpdateSyncSettings(mins, settings.wifiOnlySync)
                                    }
                                },
                            shape = RoundedCornerShape(colors.buttonRadius),
                            color = if (selected) colors.accent else colors.surface,
                            border = BorderStroke(1.dp, if (selected) colors.accent else colors.separator),
                        ) {
                            Text(
                                text = label,
                                style = TabularMonoStyle.copy(
                                    fontSize = 12.sp,
                                    fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Medium,
                                ),
                                color = if (selected) colors.accentForeground else colors.foreground,
                                modifier = Modifier.padding(horizontal = 12.dp, vertical = 7.dp),
                            )
                        }
                    }
                }

                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    Text(
                        text = strings.bgSyncWifiOnly,
                        style = MaterialTheme.typography.bodyMedium,
                        color = colors.foreground,
                    )
                    Switch(
                        checked = settings.wifiOnlySync,
                        onCheckedChange = { wifiOnly ->
                            scope.launch {
                                onUpdateSyncSettings(settings.syncIntervalMinutes, wifiOnly)
                            }
                        },
                        colors = SwitchDefaults.colors(
                            checkedThumbColor = colors.accentForeground,
                            checkedTrackColor = colors.accent,
                        ),
                    )
                }

                if (hasLocalWorkspace) {
                    OutlinedButton(
                        onClick = {
                            if (syncingNow) return@OutlinedButton
                            syncingNow = true
                            syncMessage = null
                            scope.launch {
                                try {
                                    val count = onSyncNow()
                                    syncMessage = true to strings.bgSyncNowDone(count)
                                } catch (e: Exception) {
                                    syncMessage = false to strings.bgSyncNowError(e.message ?: e.javaClass.simpleName)
                                } finally {
                                    syncingNow = false
                                }
                            }
                        },
                        enabled = !syncingNow,
                        modifier = Modifier.fillMaxWidth(),
                        shape = RoundedCornerShape(colors.buttonRadius),
                        border = BorderStroke(1.dp, colors.border),
                        colors = ButtonDefaults.outlinedButtonColors(contentColor = colors.foreground),
                    ) {
                        if (syncingNow) {
                            CircularProgressIndicator(modifier = Modifier.size(15.dp), strokeWidth = 2.dp)
                            Spacer(modifier = Modifier.width(6.dp))
                            Text(strings.bgSyncNowRunning)
                        } else {
                            Icon(Icons.Outlined.Refresh, contentDescription = null, modifier = Modifier.size(16.dp))
                            Spacer(modifier = Modifier.width(6.dp))
                            Text(strings.bgSyncNowBtn)
                        }
                    }

                    syncMessage?.let { (ok, msg) ->
                        StatusBanner(isError = !ok, isSuccess = ok, title = msg)
                    }
                }
            }

            // Section 2: Notifications
            SettingsSectionCard(
                icon = Icons.Outlined.Notifications,
                title = strings.notificationsSection,
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
                        OutlinedButton(
                            onClick = onRequestNotificationPermission,
                            modifier = Modifier.weight(1f),
                            shape = RoundedCornerShape(colors.buttonRadius),
                            border = BorderStroke(1.dp, colors.border),
                        ) {
                            Text(
                                text = strings.notificationPermissionBtn,
                                style = MaterialTheme.typography.labelMedium,
                                color = colors.foreground,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }

                    OutlinedButton(
                        onClick = { openNotificationSettings(context) },
                        modifier = Modifier.weight(1f),
                        shape = RoundedCornerShape(colors.buttonRadius),
                        border = BorderStroke(1.dp, colors.border),
                    ) {
                        Text(
                            text = strings.notificationSettingsBtn,
                            style = MaterialTheme.typography.labelMedium,
                            color = colors.foreground,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
            }

            // Section 3: Trusted Self-Signed Certificates
            SettingsSectionCard(
                icon = Icons.Outlined.Security,
                title = strings.trustedCertsSection,
            ) {
                if (trustedCerts.isEmpty()) {
                    Text(
                        text = strings.trustedCertsEmpty,
                        style = MaterialTheme.typography.bodySmall,
                        color = colors.muted,
                    )
                } else {
                    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        trustedCerts.forEach { pin ->
                            Surface(
                                modifier = Modifier.fillMaxWidth(),
                                shape = RoundedCornerShape(8.dp),
                                color = colors.surface,
                                border = BorderStroke(1.dp, colors.separator),
                            ) {
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .padding(start = 10.dp, end = 2.dp, top = 8.dp, bottom = 8.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                ) {
                                    Column(modifier = Modifier.weight(1f)) {
                                        Text(
                                            text = pin.hostPort,
                                            style = TabularMonoStyle.copy(
                                                fontSize = 12.sp,
                                                fontWeight = FontWeight.SemiBold,
                                            ),
                                            color = colors.foreground,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                        Text(
                                            text = pin.fingerprintSha256,
                                            style = TabularMonoStyle.copy(fontSize = 11.sp),
                                            color = colors.muted,
                                            maxLines = 2,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    }
                                    IconButton(
                                        onClick = {
                                            scope.launch { onRemoveTrustedCert(pin.hostPort) }
                                        },
                                    ) {
                                        Icon(
                                            imageVector = Icons.Outlined.DeleteOutline,
                                            contentDescription = strings.remove,
                                            tint = colors.danger,
                                            modifier = Modifier.size(18.dp),
                                        )
                                    }
                                }
                            }
                        }
                    }
                }
            }

            // Section 4: Collapsible Local Engine Logs Viewer
            Surface(
                modifier = Modifier.fillMaxWidth(),
                shape = RoundedCornerShape(colors.buttonRadius),
                color = colors.surfaceSecondary,
                border = BorderStroke(1.dp, colors.separator),
            ) {
                Column(modifier = Modifier.fillMaxWidth()) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clickable {
                                logsExpanded = !logsExpanded
                                if (logsExpanded) {
                                    logSnapshot = recentLogs()
                                }
                            }
                            .padding(horizontal = 14.dp, vertical = 12.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween,
                    ) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Icon(
                                imageVector = Icons.Outlined.Terminal,
                                contentDescription = null,
                                tint = colors.muted,
                                modifier = Modifier.size(17.dp),
                            )
                            Text(
                                text = strings.engineLogsSection,
                                style = MaterialTheme.typography.titleSmall,
                                color = colors.foreground,
                            )
                        }
                        Icon(
                            imageVector = Icons.Rounded.ExpandMore,
                            contentDescription = if (logsExpanded) strings.engineLogsHide else strings.engineLogsShow,
                            tint = colors.muted,
                            modifier = Modifier
                                .size(20.dp)
                                .rotate(if (logsExpanded) 180f else 0f),
                        )
                    }

                    AnimatedVisibility(visible = logsExpanded) {
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(start = 14.dp, end = 14.dp, bottom = 14.dp),
                            verticalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            HorizontalDivider(color = colors.separator)
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.End,
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                TextButton(onClick = { logSnapshot = recentLogs() }) {
                                    Icon(Icons.Outlined.Refresh, contentDescription = null, modifier = Modifier.size(15.dp))
                                    Spacer(modifier = Modifier.width(4.dp))
                                    Text(strings.retry, style = MaterialTheme.typography.labelSmall)
                                }
                                TextButton(
                                    onClick = {
                                        val content = logSnapshot.joinToString("\n")
                                        if (content.isNotBlank()) {
                                            val cm = context.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager
                                            cm?.setPrimaryClip(ClipData.newPlainText("Bryfo Logs", content))
                                            Toast.makeText(context, strings.engineLogsCopied, Toast.LENGTH_SHORT).show()
                                        }
                                    },
                                    enabled = logSnapshot.isNotEmpty(),
                                ) {
                                    Icon(Icons.Outlined.ContentCopy, contentDescription = null, modifier = Modifier.size(15.dp))
                                    Spacer(modifier = Modifier.width(4.dp))
                                    Text(strings.copy, style = MaterialTheme.typography.labelSmall)
                                }
                            }

                            Box(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .heightIn(min = 60.dp, max = 200.dp)
                                    .background(colors.background, RoundedCornerShape(8.dp))
                                    .verticalScroll(rememberScrollState())
                                    .padding(10.dp),
                            ) {
                                Text(
                                    text = if (logSnapshot.isEmpty()) strings.engineLogsEmpty else logSnapshot.joinToString("\n"),
                                    style = TabularMonoStyle.copy(fontSize = 11.sp, lineHeight = 16.sp),
                                    color = if (logSnapshot.isEmpty()) colors.muted else colors.foreground,
                                )
                            }
                        }
                    }
                }
            }

            HorizontalDivider(color = colors.separator)

            // Footer: Re-run Onboarding & App Version
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Column {
                    Text(
                        text = strings.appVersionLabel,
                        style = MaterialTheme.typography.labelSmall,
                        color = colors.muted,
                    )
                    Text(
                        text = "v${BuildConfig.VERSION_NAME} (${BuildConfig.VERSION_CODE})",
                        style = TabularMonoStyle.copy(fontSize = 12.sp),
                        color = colors.foreground,
                    )
                }

                OutlinedButton(
                    onClick = {
                        onDismiss()
                        onRerunOnboarding()
                    },
                    shape = RoundedCornerShape(colors.buttonRadius),
                    border = BorderStroke(1.dp, colors.border),
                ) {
                    Text(
                        text = strings.rerunOnboardingBtn,
                        style = MaterialTheme.typography.labelMedium,
                        color = colors.foreground,
                    )
                }
            }
        }
    }
}

@Composable
private fun SettingsSectionCard(
    icon: androidx.compose.ui.graphics.vector.ImageVector,
    title: String,
    content: @Composable () -> Unit,
) {
    val colors = BryfoThemeTokens.colors
    Surface(
        modifier = Modifier.fillMaxWidth(),
        shape = RoundedCornerShape(colors.buttonRadius),
        color = colors.surfaceSecondary,
        border = BorderStroke(1.dp, colors.separator),
    ) {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Icon(
                    imageVector = icon,
                    contentDescription = null,
                    tint = colors.muted,
                    modifier = Modifier.size(17.dp),
                )
                Text(
                    text = title,
                    style = MaterialTheme.typography.titleSmall,
                    color = colors.foreground,
                )
            }
            content()
        }
    }
}

private fun openNotificationSettings(context: Context) {
    val intent = Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS).apply {
        putExtra(Settings.EXTRA_APP_PACKAGE, context.packageName)
        addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
    }
    runCatching { context.startActivity(intent) }
        .onFailure {
            val fallback = Intent(Settings.ACTION_SETTINGS).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            runCatching { context.startActivity(fallback) }
        }
}
