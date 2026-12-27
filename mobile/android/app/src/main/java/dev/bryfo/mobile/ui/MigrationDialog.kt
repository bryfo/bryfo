package dev.bryfo.mobile.ui

import android.os.Handler
import android.os.Looper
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
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.ArrowForward
import androidx.compose.material.icons.outlined.Cloud
import androidx.compose.material.icons.outlined.Dns
import androidx.compose.material.icons.outlined.Download
import androidx.compose.material.icons.outlined.Lock
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.Shield
import androidx.compose.material.icons.outlined.Storage
import androidx.compose.material.icons.rounded.Check
import androidx.compose.material.icons.rounded.CheckCircle
import androidx.compose.material.icons.rounded.Close
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Checkbox
import androidx.compose.material3.CheckboxDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.OutlinedTextFieldDefaults
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import dev.bryfo.mobile.engine.LocalEngineHost
import dev.bryfo.mobile.migration.AndroidMigrationCoordinator
import dev.bryfo.mobile.migration.MigrationInspectResult
import dev.bryfo.mobile.migration.MigrationProgress
import dev.bryfo.mobile.migration.MigrationRequest
import dev.bryfo.mobile.migration.MigrationSummary
import dev.bryfo.mobile.workspace.WorkspaceConfig
import dev.bryfo.mobile.workspace.WorkspaceKind
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import java.util.Locale

private val MIGRATION_STAGES = listOf("authenticating", "downloading", "starting_local", "restoring")

private fun isActiveMigrationPhase(phase: String): Boolean = phase in MIGRATION_STAGES

private fun formatTransferBytes(bytes: Long): String {
    if (bytes <= 0L) return "0 KB"
    if (bytes < 1024L) return "$bytes B"
    val kb = bytes / 1024.0
    if (kb < 1024.0) {
        return if (kb >= 100.0) String.format(Locale.US, "%.0f KB", kb)
        else String.format(Locale.US, "%.1f KB", kb)
    }
    val mb = kb / 1024.0
    return if (mb >= 100.0) String.format(Locale.US, "%.0f MB", mb)
    else String.format(Locale.US, "%.2f MB", mb)
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun MigrationDialog(
    strings: BryfoStrings,
    remoteWorkspaces: List<WorkspaceConfig>,
    coordinator: AndroidMigrationCoordinator,
    localEngine: LocalEngineHost,
    onFocusSourceWorkspace: (WorkspaceConfig) -> Unit,
    onOpenLocalWorkspace: suspend () -> Unit,
    onDismiss: () -> Unit,
) {
    val colors = BryfoThemeTokens.colors
    val scope = rememberCoroutineScope()
    val mainHandler = remember { Handler(Looper.getMainLooper()) }

    var selectedId by remember(remoteWorkspaces) {
        mutableStateOf(remoteWorkspaces.firstOrNull()?.id.orEmpty())
    }
    val selectedWorkspace = remoteWorkspaces.firstOrNull { it.id == selectedId }

    var inspectSeq by remember { mutableIntStateOf(0) }
    var inspecting by remember { mutableStateOf(false) }
    var inspectResult by remember { mutableStateOf<MigrationInspectResult?>(null) }

    var migrationScope by remember { mutableStateOf("config_only") }
    var includeCredentials by remember { mutableStateOf(true) }
    var stepUpPassword by remember { mutableStateOf("") }
    var stepUpTotp by remember { mutableStateOf("") }

    var progress by remember { mutableStateOf(MigrationProgress(phase = "idle", message = "")) }
    var localError by remember { mutableStateOf<String?>(null) }
    var summary by remember { mutableStateOf<MigrationSummary?>(null) }
    var submitting by remember { mutableStateOf(false) }
    var cancelling by remember { mutableStateOf(false) }
    var openingLocal by remember { mutableStateOf(false) }

    val inProgress = isActiveMigrationPhase(progress.phase) || submitting
    val isDone = progress.phase == "done" && summary != null

    // Auto-inspect session when source workspace changes or user taps Re-check
    LaunchedEffect(selectedId, inspectSeq) {
        val ws = selectedWorkspace ?: run {
            inspectResult = null
            return@LaunchedEffect
        }
        if (inProgress || isDone) return@LaunchedEffect
        val reqSeq = inspectSeq
        val targetId = ws.id
        inspecting = true
        inspectResult = null
        localError = null
        stepUpPassword = ""
        stepUpTotp = ""
        val res = runCatching { coordinator.inspectSource(ws) }
            .getOrElse { MigrationInspectResult(loggedIn = false, error = it.message ?: it.javaClass.simpleName) }
        if (selectedId == targetId && inspectSeq == reqSeq) {
            inspectResult = res
            inspecting = false
        }
    }

    val errorMessage = localError ?: if (progress.phase == "error") progress.error else null
    val needsReauth = errorMessage?.contains("STEP_UP_REAUTH_REQUIRED") == true
    val loggedIn = inspectResult?.loggedIn == true
    val hasTotp = inspectResult?.totpEnabled == true
    val hasPassword = inspectResult?.hasPassword == true
    val hasPasskeys = inspectResult?.hasPasskeys == true
    val isPasskeyOnly = loggedIn && hasPasskeys && !hasPassword && !hasTotp
    val showPasswordInput = loggedIn && hasPassword
    val showTotpInput = loggedIn && hasTotp
    val showOidcFreshNote = loggedIn && !hasPassword && !hasTotp && !hasPasskeys

    val activeStageIndex = MIGRATION_STAGES.indexOf(progress.phase)
    val canCancel = progress.phase == "downloading" || progress.phase == "restoring"

    fun startMigration() {
        val ws = selectedWorkspace ?: return
        if (!loggedIn || inProgress) return

        val trimmedPwd = stepUpPassword.trim()
        val trimmedTotp = stepUpTotp.trim()
        if (isPasskeyOnly) {
            localError = strings.migratePasskeyOnlyHint
            return
        }
        if ((hasTotp && trimmedTotp.isEmpty()) || (hasPassword && !hasTotp && trimmedPwd.isEmpty())) {
            localError = strings.migrateEmptyStepUpError
            return
        }

        submitting = true
        cancelling = false
        localError = null
        summary = null
        progress = MigrationProgress(phase = "authenticating", message = strings.migrateStageAuthenticating)

        scope.launch {
            try {
                val res = coordinator.migrateToLocal(
                    req = MigrationRequest(
                        sourceWorkspace = ws,
                        scope = migrationScope,
                        includeCredentials = includeCredentials,
                        stepUpPassword = trimmedPwd,
                        stepUpTotp = trimmedTotp,
                    ),
                    localEngine = localEngine,
                    onProgress = { next ->
                        mainHandler.post { progress = next }
                    },
                )
                summary = res
                stepUpPassword = ""
                stepUpTotp = ""
            } catch (_: CancellationException) {
                localError = null
            } catch (e: Exception) {
                localError = e.message ?: e.javaClass.simpleName
            } finally {
                submitting = false
                cancelling = false
            }
        }
    }

    Dialog(
        onDismissRequest = { if (!inProgress) onDismiss() },
        properties = DialogProperties(
            dismissOnBackPress = !inProgress,
            dismissOnClickOutside = !inProgress,
            usePlatformDefaultWidth = false,
        ),
    ) {
        Surface(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 16.dp, vertical = 24.dp),
            shape = RoundedCornerShape(colors.cardRadius),
            color = colors.surface,
            border = BorderStroke(colors.borderWidth, colors.border),
            shadowElevation = 6.dp,
        ) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .verticalScroll(rememberScrollState())
                    .padding(18.dp),
                verticalArrangement = Arrangement.spacedBy(14.dp),
            ) {
                // Header
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.Top,
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    Row(
                        modifier = Modifier.weight(1f),
                        verticalAlignment = Alignment.Top,
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        Box(
                            modifier = Modifier
                                .size(34.dp)
                                .background(colors.accentSoft, RoundedCornerShape(9.dp)),
                            contentAlignment = Alignment.Center,
                        ) {
                            Icon(
                                imageVector = Icons.Outlined.Download,
                                contentDescription = null,
                                tint = colors.accent,
                                modifier = Modifier.size(18.dp),
                            )
                        }
                        Column(modifier = Modifier.weight(1f)) {
                            Text(
                                text = strings.migrateTitle,
                                style = MaterialTheme.typography.titleMedium,
                                color = colors.foreground,
                            )
                            Spacer(modifier = Modifier.height(2.dp))
                            Text(
                                text = strings.migrateSubtitle,
                                style = MaterialTheme.typography.bodySmall,
                                color = colors.muted,
                            )
                        }
                    }

                    IconButton(onClick = onDismiss, enabled = !inProgress) {
                        Icon(
                            imageVector = Icons.Rounded.Close,
                            contentDescription = strings.close,
                            tint = if (inProgress) colors.muted.copy(alpha = 0.35f) else colors.muted,
                        )
                    }
                }

                // Step 2: In progress
                if (inProgress) {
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
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.SpaceBetween,
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                Text(
                                    text = strings.migrateProgressTitle,
                                    style = MaterialTheme.typography.titleSmall,
                                    color = colors.foreground,
                                )
                                if (progress.bytesTransferred > 0L) {
                                    NeutralTag(
                                        text = "${strings.migrateTransferredLabel}: ${formatTransferBytes(progress.bytesTransferred)}",
                                    )
                                }
                            }

                            LinearProgressIndicator(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .height(4.dp)
                                    .clip(RoundedCornerShape(2.dp)),
                                color = colors.accent,
                                trackColor = colors.separator,
                            )

                            MIGRATION_STAGES.forEachIndexed { idx, stage ->
                                val completed = activeStageIndex > idx
                                val current = activeStageIndex == idx
                                val label = when (stage) {
                                    "authenticating" -> strings.migrateStageAuthenticating
                                    "downloading" -> strings.migrateStageDownloading
                                    "starting_local" -> strings.migrateStageStartingLocal
                                    else -> strings.migrateStageRestoring
                                }
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                                ) {
                                    Box(
                                        modifier = Modifier.size(18.dp),
                                        contentAlignment = Alignment.Center,
                                    ) {
                                        when {
                                            completed -> Icon(
                                                imageVector = Icons.Rounded.CheckCircle,
                                                contentDescription = null,
                                                tint = colors.success,
                                                modifier = Modifier.size(16.dp),
                                            )

                                            current -> CircularProgressIndicator(
                                                modifier = Modifier.size(14.dp),
                                                strokeWidth = 2.dp,
                                                color = colors.accent,
                                            )

                                            else -> Box(
                                                modifier = Modifier
                                                    .size(7.dp)
                                                    .background(colors.muted.copy(alpha = 0.4f), CircleShape),
                                            )
                                        }
                                    }
                                    Text(
                                        text = label,
                                        style = MaterialTheme.typography.bodySmall.copy(
                                            fontWeight = if (current) FontWeight.SemiBold else FontWeight.Normal,
                                        ),
                                        color = if (current || completed) colors.foreground else colors.muted,
                                    )
                                }
                            }
                        }
                    }

                    if (progress.fallbackLegacyExport) {
                        StatusBanner(
                            isError = false,
                            isSuccess = false,
                            title = strings.migrateFallbackLegacyNote,
                        )
                    }

                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(
                            text = strings.migrateProgressKeepOpen,
                            style = MaterialTheme.typography.labelSmall,
                            color = colors.muted,
                            modifier = Modifier.weight(1f),
                        )
                        if (canCancel) {
                            Spacer(modifier = Modifier.width(8.dp))
                            OutlinedButton(
                                onClick = {
                                    cancelling = true
                                    coordinator.cancel()
                                },
                                enabled = !cancelling,
                                shape = RoundedCornerShape(colors.buttonRadius),
                                border = BorderStroke(1.dp, colors.border),
                            ) {
                                Text(
                                    text = if (cancelling) strings.migrateCancelling else strings.migrateCancelBtn,
                                    style = MaterialTheme.typography.labelMedium,
                                )
                            }
                        }
                    }
                } else if (isDone && summary != null) {
                    // Step 3: Done summary
                    val done = summary!!
                    StatusBanner(
                        isError = false,
                        isSuccess = true,
                        title = strings.migrateDoneTitle,
                        subtitle = if (migrationScope == "full") strings.migrateDoneScopeFull else strings.migrateDoneScopeConfig,
                    )

                    FlowRow(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        SummaryChip(label = strings.migrateSummaryAccounts, value = done.accountsRestored.toString())
                        SummaryChip(label = strings.migrateSummaryCreds, value = done.credentialsRestored.toString())
                        SummaryChip(label = strings.migrateSummaryLabels, value = done.labelsRestored.toString())
                        SummaryChip(label = strings.migrateSummaryRules, value = done.rulesRestored.toString())
                        SummaryChip(label = strings.migrateSummaryTemplates, value = done.templatesRestored.toString())
                        SummaryChip(label = strings.migrateSummaryContacts, value = done.contactsRestored.toString())
                    }

                    Surface(
                        modifier = Modifier.fillMaxWidth(),
                        shape = RoundedCornerShape(colors.buttonRadius),
                        color = colors.surfaceSecondary,
                        border = BorderStroke(1.dp, colors.separator),
                    ) {
                        Column(
                            modifier = Modifier.padding(12.dp),
                            verticalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            Text(
                                text = strings.migrateSummaryMessages,
                                style = MaterialTheme.typography.labelSmall,
                                color = colors.muted,
                            )
                            if (migrationScope == "full" || done.messagesRestored > 0 || done.messagesSkipped > 0 || done.messagesFailed > 0) {
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    horizontalArrangement = Arrangement.SpaceBetween,
                                ) {
                                    MetricItem(label = strings.migrateSummaryImported, value = done.messagesRestored.toString())
                                    MetricItem(label = strings.migrateSummarySkipped, value = done.messagesSkipped.toString())
                                    MetricItem(
                                        label = strings.migrateSummaryFailed,
                                        value = done.messagesFailed.toString(),
                                        isError = done.messagesFailed > 0,
                                    )
                                }
                            } else {
                                Text(
                                    text = strings.migrateSummaryConfigOnlyNote,
                                    style = MaterialTheme.typography.bodySmall,
                                    color = colors.muted,
                                )
                            }
                        }
                    }

                    if (done.hasCredentialsVault && !done.credentialsUnlocked) {
                        StatusBanner(isError = false, isSuccess = false, title = strings.migrateVaultLockedWarning)
                    }

                    if (done.omittedRemoteAttachments > 0) {
                        StatusBanner(
                            isError = false,
                            isSuccess = false,
                            title = strings.migrateOmittedRemoteWarn(done.omittedRemoteAttachments),
                        )
                    }

                    if (done.authRequiredAccounts.isNotEmpty()) {
                        StatusBanner(
                            isError = false,
                            isSuccess = false,
                            title = strings.migrateAuthRequiredTitle,
                            subtitle = "${strings.migrateAuthRequiredDesc}\n" +
                                done.authRequiredAccounts.joinToString("\n") { "• $it" },
                        )
                    }

                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End),
                    ) {
                        OutlinedButton(
                            onClick = onDismiss,
                            shape = RoundedCornerShape(colors.buttonRadius),
                            border = BorderStroke(1.dp, colors.border),
                        ) {
                            Text(strings.close, color = colors.foreground)
                        }
                        Button(
                            onClick = {
                                if (openingLocal) return@Button
                                openingLocal = true
                                scope.launch {
                                    try {
                                        onOpenLocalWorkspace()
                                        onDismiss()
                                    } finally {
                                        openingLocal = false
                                    }
                                }
                            },
                            enabled = !openingLocal,
                            shape = RoundedCornerShape(colors.buttonRadius),
                            colors = ButtonDefaults.buttonColors(
                                containerColor = colors.accent,
                                contentColor = colors.accentForeground,
                            ),
                        ) {
                            Icon(Icons.Outlined.Storage, contentDescription = null, modifier = Modifier.size(16.dp))
                            Spacer(modifier = Modifier.width(6.dp))
                            Text(strings.migrateOpenLocalBtn)
                        }
                    }
                } else {
                    // Step 1: Configure & authenticate
                    if (remoteWorkspaces.isEmpty()) {
                        StatusBanner(isError = false, isSuccess = false, title = strings.migrateNoSources)
                        Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                            OutlinedButton(onClick = onDismiss, shape = RoundedCornerShape(colors.buttonRadius)) {
                                Text(strings.close, color = colors.foreground)
                            }
                        }
                    } else {
                        Text(
                            text = strings.migrateSourceLabel,
                            style = MaterialTheme.typography.labelMedium,
                            color = colors.foreground,
                        )

                        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            remoteWorkspaces.forEach { ws ->
                                val selected = ws.id == selectedId
                                Surface(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clip(RoundedCornerShape(colors.buttonRadius))
                                        .clickable { selectedId = ws.id },
                                    shape = RoundedCornerShape(colors.buttonRadius),
                                    color = if (selected) colors.accentSoft else colors.surfaceSecondary,
                                    border = BorderStroke(
                                        1.dp,
                                        if (selected) colors.accent.copy(alpha = 0.6f) else colors.separator,
                                    ),
                                ) {
                                    Row(
                                        modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                                    ) {
                                        if (ws.kind == WorkspaceKind.CLOUD) {
                                            BryfoLogoMark(modifier = Modifier.size(24.dp))
                                        } else {
                                            Icon(
                                                imageVector = Icons.Outlined.Dns,
                                                contentDescription = null,
                                                tint = colors.foreground,
                                                modifier = Modifier.size(20.dp),
                                            )
                                        }
                                        Column(modifier = Modifier.weight(1f)) {
                                            Text(
                                                text = ws.name,
                                                style = MaterialTheme.typography.titleSmall,
                                                color = colors.foreground,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis,
                                            )
                                            Text(
                                                text = ws.url,
                                                style = TabularMonoStyle.copy(fontSize = 11.sp),
                                                color = colors.muted,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis,
                                            )
                                        }
                                        if (selected) {
                                            Icon(
                                                imageVector = Icons.Rounded.Check,
                                                contentDescription = null,
                                                tint = colors.accent,
                                                modifier = Modifier.size(18.dp),
                                            )
                                        }
                                    }
                                }
                            }
                        }

                        // Session inspection status
                        if (inspecting) {
                            Surface(
                                modifier = Modifier.fillMaxWidth(),
                                shape = RoundedCornerShape(colors.buttonRadius),
                                color = colors.surfaceSecondary,
                            ) {
                                Row(
                                    modifier = Modifier.padding(12.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                                ) {
                                    CircularProgressIndicator(
                                        modifier = Modifier.size(16.dp),
                                        strokeWidth = 2.dp,
                                        color = colors.accent,
                                    )
                                    Text(
                                        text = strings.migrateInspecting,
                                        style = MaterialTheme.typography.bodySmall,
                                        color = colors.muted,
                                    )
                                }
                            }
                        } else if (inspectResult != null && !loggedIn) {
                            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                                StatusBanner(
                                    isError = false,
                                    isSuccess = false,
                                    title = strings.migrateNotLoggedInTitle,
                                    subtitle = inspectResult?.error?.takeIf { it.isNotBlank() }
                                        ?: strings.migrateNotLoggedInDesc,
                                )
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End),
                                ) {
                                    OutlinedButton(
                                        onClick = { inspectSeq++ },
                                        shape = RoundedCornerShape(colors.buttonRadius),
                                        border = BorderStroke(1.dp, colors.border),
                                    ) {
                                        Icon(Icons.Outlined.Refresh, contentDescription = null, modifier = Modifier.size(15.dp))
                                        Spacer(modifier = Modifier.width(4.dp))
                                        Text(strings.migrateRecheckBtn, style = MaterialTheme.typography.labelMedium)
                                    }
                                    selectedWorkspace?.let { ws ->
                                        OutlinedButton(
                                            onClick = {
                                                onDismiss()
                                                onFocusSourceWorkspace(ws)
                                            },
                                            shape = RoundedCornerShape(colors.buttonRadius),
                                            border = BorderStroke(1.dp, colors.accent),
                                        ) {
                                            Icon(Icons.Outlined.Cloud, contentDescription = null, modifier = Modifier.size(15.dp))
                                            Spacer(modifier = Modifier.width(4.dp))
                                            Text(
                                                text = strings.migrateGoSignInBtn,
                                                style = MaterialTheme.typography.labelMedium,
                                                color = colors.accent,
                                            )
                                        }
                                    }
                                }
                            }
                        } else if (loggedIn) {
                            StatusBanner(
                                isError = false,
                                isSuccess = true,
                                title = "${strings.migrateLoggedInLabel}: ${inspectResult?.email ?: inspectResult?.displayName ?: "—"}",
                            )
                        }

                        // Scope selector
                        Text(
                            text = strings.migrateScopeLabel,
                            style = MaterialTheme.typography.labelMedium,
                            color = colors.foreground,
                        )
                        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            ScopeOptionCard(
                                selected = migrationScope == "config_only",
                                title = strings.migrateScopeConfigTitle,
                                tag = strings.migrateScopeConfigTag,
                                desc = strings.migrateScopeConfigDesc,
                                onClick = { migrationScope = "config_only" },
                            )
                            ScopeOptionCard(
                                selected = migrationScope == "full",
                                title = strings.migrateScopeFullTitle,
                                tag = null,
                                desc = strings.migrateScopeFullDesc,
                                onClick = { migrationScope = "full" },
                            )
                        }

                        // Encrypted credentials toggle
                        Surface(
                            modifier = Modifier.fillMaxWidth(),
                            shape = RoundedCornerShape(colors.buttonRadius),
                            color = colors.surfaceSecondary,
                            border = BorderStroke(1.dp, colors.separator),
                        ) {
                            Column(
                                modifier = Modifier
                                    .clickable { includeCredentials = !includeCredentials }
                                    .padding(horizontal = 10.dp, vertical = 10.dp),
                                verticalArrangement = Arrangement.spacedBy(4.dp),
                            ) {
                                Row(verticalAlignment = Alignment.CenterVertically) {
                                    Checkbox(
                                        checked = includeCredentials,
                                        onCheckedChange = { includeCredentials = it },
                                        colors = CheckboxDefaults.colors(checkedColor = colors.accent),
                                    )
                                    Text(
                                        text = strings.migrateIncludeCredsLabel,
                                        style = MaterialTheme.typography.bodySmall.copy(fontWeight = FontWeight.Medium),
                                        color = colors.foreground,
                                    )
                                }
                                Row(
                                    modifier = Modifier.padding(start = 12.dp, end = 6.dp),
                                    verticalAlignment = Alignment.Top,
                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                ) {
                                    Icon(
                                        imageVector = Icons.Outlined.Shield,
                                        contentDescription = null,
                                        tint = colors.success,
                                        modifier = Modifier
                                            .padding(top = 1.dp)
                                            .size(14.dp),
                                    )
                                    Text(
                                        text = strings.migrateIncludeCredsNote,
                                        style = MaterialTheme.typography.labelSmall,
                                        color = colors.muted,
                                    )
                                }
                            }
                        }

                        // Step-Up inputs
                        if (loggedIn) {
                            Surface(
                                modifier = Modifier.fillMaxWidth(),
                                shape = RoundedCornerShape(colors.buttonRadius),
                                color = colors.surfaceSecondary,
                                border = BorderStroke(1.dp, colors.separator),
                            ) {
                                Column(
                                    modifier = Modifier.padding(12.dp),
                                    verticalArrangement = Arrangement.spacedBy(10.dp),
                                ) {
                                    Row(
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                                    ) {
                                        Icon(
                                            imageVector = Icons.Outlined.Lock,
                                            contentDescription = null,
                                            tint = colors.muted,
                                            modifier = Modifier.size(15.dp),
                                        )
                                        Text(
                                            text = strings.migrateStepUpTitle,
                                            style = MaterialTheme.typography.labelMedium.copy(fontWeight = FontWeight.SemiBold),
                                            color = colors.foreground,
                                        )
                                    }

                                    if (showPasswordInput) {
                                        OutlinedTextField(
                                            value = stepUpPassword,
                                            onValueChange = { stepUpPassword = it },
                                            modifier = Modifier.fillMaxWidth(),
                                            singleLine = true,
                                            label = { Text(strings.migratePasswordLabel) },
                                            placeholder = { Text(strings.migratePasswordPlaceholder) },
                                            visualTransformation = PasswordVisualTransformation(),
                                            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password),
                                            shape = RoundedCornerShape(colors.buttonRadius),
                                            colors = OutlinedTextFieldDefaults.colors(
                                                focusedBorderColor = colors.accent,
                                                unfocusedBorderColor = colors.fieldBorder,
                                                focusedContainerColor = colors.fieldBackground,
                                                unfocusedContainerColor = colors.fieldBackground,
                                            ),
                                        )
                                    }

                                    if (showTotpInput) {
                                        OutlinedTextField(
                                            value = stepUpTotp,
                                            onValueChange = { stepUpTotp = it },
                                            modifier = Modifier.fillMaxWidth(),
                                            singleLine = true,
                                            label = { Text(strings.migrateTotpLabel) },
                                            placeholder = { Text(strings.migrateTotpPlaceholder) },
                                            textStyle = TabularMonoStyle.copy(fontSize = 13.sp),
                                            shape = RoundedCornerShape(colors.buttonRadius),
                                            colors = OutlinedTextFieldDefaults.colors(
                                                focusedBorderColor = colors.accent,
                                                unfocusedBorderColor = colors.fieldBorder,
                                                focusedContainerColor = colors.fieldBackground,
                                                unfocusedContainerColor = colors.fieldBackground,
                                            ),
                                        )
                                    }

                                    if (isPasskeyOnly) {
                                        StatusBanner(
                                            isError = false,
                                            isSuccess = false,
                                            title = strings.migratePasskeyOnlyHint,
                                        )
                                    }

                                    if (showOidcFreshNote) {
                                        Text(
                                            text = strings.migrateOidcFreshNote,
                                            style = MaterialTheme.typography.labelSmall,
                                            color = colors.muted,
                                        )
                                    }
                                }
                            }
                        }

                        // Error banner with OIDC re-auth button on STEP_UP_REAUTH_REQUIRED
                        if (!errorMessage.isNullOrBlank()) {
                            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                                StatusBanner(
                                    isError = true,
                                    isSuccess = false,
                                    title = errorMessage,
                                    subtitle = strings.migrateRetryHint,
                                )
                                if (needsReauth && selectedWorkspace != null) {
                                    Row(
                                        modifier = Modifier.fillMaxWidth(),
                                        horizontalArrangement = Arrangement.End,
                                    ) {
                                        OutlinedButton(
                                            onClick = {
                                                onDismiss()
                                                onFocusSourceWorkspace(selectedWorkspace)
                                            },
                                            shape = RoundedCornerShape(colors.buttonRadius),
                                            border = BorderStroke(1.dp, colors.danger),
                                        ) {
                                            Icon(Icons.Outlined.Cloud, contentDescription = null, modifier = Modifier.size(15.dp))
                                            Spacer(modifier = Modifier.width(5.dp))
                                            Text(strings.migrateReauthBtn, color = colors.danger)
                                            Spacer(modifier = Modifier.width(4.dp))
                                            Icon(
                                                Icons.AutoMirrored.Rounded.ArrowForward,
                                                contentDescription = null,
                                                tint = colors.danger,
                                                modifier = Modifier.size(15.dp),
                                            )
                                        }
                                    }
                                }
                            }
                        }

                        HorizontalDivider(color = colors.separator)

                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End),
                        ) {
                            OutlinedButton(
                                onClick = onDismiss,
                                shape = RoundedCornerShape(colors.buttonRadius),
                                border = BorderStroke(1.dp, colors.border),
                            ) {
                                Text(strings.cancel, color = colors.foreground)
                            }
                            Button(
                                onClick = ::startMigration,
                                enabled = selectedWorkspace != null && !inspecting && loggedIn && !isPasskeyOnly,
                                shape = RoundedCornerShape(colors.buttonRadius),
                                colors = ButtonDefaults.buttonColors(
                                    containerColor = colors.accent,
                                    contentColor = colors.accentForeground,
                                ),
                            ) {
                                Icon(Icons.Outlined.Download, contentDescription = null, modifier = Modifier.size(16.dp))
                                Spacer(modifier = Modifier.width(6.dp))
                                Text(strings.migrateStartBtn)
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun ScopeOptionCard(
    selected: Boolean,
    title: String,
    tag: String?,
    desc: String,
    onClick: () -> Unit,
) {
    val colors = BryfoThemeTokens.colors
    Surface(
        modifier = Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(colors.buttonRadius))
            .clickable(onClick = onClick),
        shape = RoundedCornerShape(colors.buttonRadius),
        color = if (selected) colors.accentSoft else colors.surfaceSecondary,
        border = BorderStroke(1.dp, if (selected) colors.accent.copy(alpha = 0.6f) else colors.separator),
    ) {
        Row(
            modifier = Modifier.padding(12.dp),
            verticalAlignment = Alignment.Top,
            horizontalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    Text(
                        text = title,
                        style = MaterialTheme.typography.titleSmall,
                        color = colors.foreground,
                    )
                    if (!tag.isNullOrBlank()) {
                        NeutralTag(text = tag)
                    }
                }
                Text(
                    text = desc,
                    style = MaterialTheme.typography.bodySmall,
                    color = colors.muted,
                )
            }
            Box(
                modifier = Modifier
                    .padding(top = 2.dp)
                    .size(18.dp)
                    .background(
                        color = if (selected) colors.accent else colors.surface,
                        shape = CircleShape,
                    ),
                contentAlignment = Alignment.Center,
            ) {
                if (selected) {
                    Icon(
                        imageVector = Icons.Rounded.Check,
                        contentDescription = null,
                        tint = colors.accentForeground,
                        modifier = Modifier.size(12.dp),
                    )
                }
            }
        }
    }
}

@Composable
private fun SummaryChip(label: String, value: String) {
    val colors = BryfoThemeTokens.colors
    Surface(
        shape = RoundedCornerShape(colors.buttonRadius),
        color = colors.surfaceSecondary,
        border = BorderStroke(1.dp, colors.separator),
    ) {
        Row(
            modifier = Modifier.padding(horizontal = 10.dp, vertical = 6.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            Text(
                text = label,
                style = MaterialTheme.typography.labelSmall,
                color = colors.muted,
            )
            Text(
                text = value,
                style = TabularMonoStyle.copy(fontSize = 12.sp, fontWeight = FontWeight.SemiBold),
                color = colors.foreground,
            )
        }
    }
}

@Composable
private fun MetricItem(label: String, value: String, isError: Boolean = false) {
    val colors = BryfoThemeTokens.colors
    Column {
        Text(
            text = label,
            style = MaterialTheme.typography.labelSmall,
            color = colors.muted,
        )
        Text(
            text = value,
            style = TabularMonoStyle.copy(fontSize = 14.sp, fontWeight = FontWeight.SemiBold),
            color = if (isError) colors.danger else colors.foreground,
        )
    }
}
