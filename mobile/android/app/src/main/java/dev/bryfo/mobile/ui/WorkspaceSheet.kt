package dev.bryfo.mobile.ui

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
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
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Cloud
import androidx.compose.material.icons.outlined.DeleteOutline
import androidx.compose.material.icons.outlined.Dns
import androidx.compose.material.icons.outlined.Download
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.Settings
import androidx.compose.material.icons.outlined.Storage
import androidx.compose.material.icons.rounded.Check
import androidx.compose.material.icons.rounded.Close
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.OutlinedTextFieldDefaults
import androidx.compose.material3.Surface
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
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import dev.bryfo.mobile.workspace.CertPinTrust
import dev.bryfo.mobile.workspace.DiscoveryResult
import dev.bryfo.mobile.workspace.LocalEngineSnapshot
import dev.bryfo.mobile.workspace.ServerDiscovery
import dev.bryfo.mobile.workspace.WorkspaceConfig
import dev.bryfo.mobile.workspace.WorkspaceKind
import kotlinx.coroutines.launch

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun WorkspaceSheet(
    strings: BryfoStrings,
    workspaces: List<WorkspaceConfig>,
    activeWorkspaceId: String,
    engineSnapshot: LocalEngineSnapshot,
    certPinTrust: CertPinTrust?,
    onDismiss: () -> Unit,
    onSelectWorkspace: (WorkspaceConfig) -> Unit,
    onAddCloud: suspend () -> Unit,
    onAddSelfHosted: suspend (name: String, url: String, discovery: DiscoveryResult?) -> Unit,
    onEnableLocal: suspend () -> Unit,
    onDeleteWorkspace: suspend (WorkspaceConfig) -> Unit,
    onRestartEngine: suspend () -> Unit,
    onOpenMigration: () -> Unit,
    onOpenSettings: () -> Unit,
) {
    val colors = BryfoThemeTokens.colors
    val scope = rememberCoroutineScope()
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)

    var showAddForm by remember { mutableStateOf(false) }
    var serverUrl by remember { mutableStateOf("") }
    var serverName by remember { mutableStateOf("") }
    var probing by remember { mutableStateOf(false) }
    var probeResult by remember { mutableStateOf<DiscoveryResult?>(null) }
    var busyAction by remember { mutableStateOf(false) }
    var actionError by remember { mutableStateOf<String?>(null) }
    var pendingDelete by remember { mutableStateOf<WorkspaceConfig?>(null) }

    val hasLocal = workspaces.any { it.kind == WorkspaceKind.LOCAL }
    val hasRemote = workspaces.any { it.kind != WorkspaceKind.LOCAL }
    val canDelete = workspaces.size > 1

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
            verticalArrangement = Arrangement.spacedBy(14.dp),
        ) {
            // Header
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.Top,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Column(modifier = Modifier.weight(1f)) {
                    Text(
                        text = strings.switcherTitle,
                        style = MaterialTheme.typography.titleMedium,
                        color = colors.foreground,
                    )
                    Spacer(modifier = Modifier.height(2.dp))
                    Text(
                        text = strings.switcherHint,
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

            // Connected workspaces list
            Text(
                text = strings.switcherConnectedSection,
                style = MaterialTheme.typography.labelSmall,
                color = colors.muted,
            )

            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                workspaces.forEach { ws ->
                    val isActive = ws.id == activeWorkspaceId
                    val kindLabel = when (ws.kind) {
                        WorkspaceKind.CLOUD -> strings.kindCloud
                        WorkspaceKind.SELF_HOSTED -> strings.kindSelfHosted
                        WorkspaceKind.LOCAL -> strings.kindLocal
                    }
                    Surface(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(RoundedCornerShape(colors.buttonRadius))
                            .clickable {
                                onSelectWorkspace(ws)
                                onDismiss()
                            },
                        shape = RoundedCornerShape(colors.buttonRadius),
                        color = if (isActive) colors.accentSoft else colors.surfaceSecondary,
                        border = if (isActive) {
                            BorderStroke(1.dp, colors.accent.copy(alpha = 0.55f))
                        } else {
                            BorderStroke(1.dp, colors.separator)
                        },
                    ) {
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(start = 0.dp, end = 6.dp, top = 10.dp, bottom = 10.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            // 3dp left active bar per DESIGN.md
                            Box(
                                modifier = Modifier
                                    .width(3.dp)
                                    .height(28.dp)
                                    .background(
                                        color = if (isActive) colors.accent else colors.surfaceSecondary,
                                        shape = RoundedCornerShape(topEnd = 2.dp, bottomEnd = 2.dp),
                                    ),
                            )
                            Spacer(modifier = Modifier.width(10.dp))

                            when (ws.kind) {
                                WorkspaceKind.CLOUD -> BryfoLogoMark(modifier = Modifier.size(30.dp))
                                WorkspaceKind.LOCAL -> Box(
                                    modifier = Modifier
                                        .size(30.dp)
                                        .background(colors.surface, RoundedCornerShape(7.dp)),
                                    contentAlignment = Alignment.Center,
                                ) {
                                    Icon(
                                        imageVector = Icons.Outlined.Storage,
                                        contentDescription = null,
                                        tint = colors.foreground,
                                        modifier = Modifier.size(16.dp),
                                    )
                                }

                                WorkspaceKind.SELF_HOSTED -> Box(
                                    modifier = Modifier
                                        .size(30.dp)
                                        .background(colors.surface, RoundedCornerShape(7.dp)),
                                    contentAlignment = Alignment.Center,
                                ) {
                                    Icon(
                                        imageVector = Icons.Outlined.Dns,
                                        contentDescription = null,
                                        tint = colors.foreground,
                                        modifier = Modifier.size(16.dp),
                                    )
                                }
                            }

                            Spacer(modifier = Modifier.width(10.dp))

                            Column(modifier = Modifier.weight(1f)) {
                                Row(
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                ) {
                                    Text(
                                        text = ws.name,
                                        style = MaterialTheme.typography.titleSmall,
                                        color = colors.foreground,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                    NeutralTag(text = kindLabel)
                                    if (isActive) {
                                        Text(
                                            text = strings.switcherActiveBadge,
                                            style = MaterialTheme.typography.labelSmall.copy(fontWeight = FontWeight.SemiBold),
                                            color = colors.accent,
                                        )
                                    }
                                }
                                Text(
                                    text = ws.url,
                                    style = TabularMonoStyle.copy(fontSize = 11.sp),
                                    color = colors.muted,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }

                            IconButton(
                                onClick = { pendingDelete = ws },
                                enabled = canDelete && !busyAction,
                            ) {
                                Icon(
                                    imageVector = Icons.Outlined.DeleteOutline,
                                    contentDescription = if (canDelete) strings.remove else strings.cannotDeleteLastWorkspace,
                                    tint = if (canDelete) colors.muted else colors.muted.copy(alpha = 0.35f),
                                    modifier = Modifier.size(19.dp),
                                )
                            }
                        }
                    }
                }
            }

            // Quick add / enable buttons
            Text(
                text = strings.switcherAddSection,
                style = MaterialTheme.typography.labelSmall,
                color = colors.muted,
            )

            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                OutlinedButton(
                    onClick = {
                        busyAction = true
                        actionError = null
                        scope.launch {
                            try {
                                onAddCloud()
                                onDismiss()
                            } catch (e: Exception) {
                                actionError = e.message ?: e.javaClass.simpleName
                            } finally {
                                busyAction = false
                            }
                        }
                    },
                    enabled = !busyAction,
                    modifier = Modifier.weight(1f),
                    shape = RoundedCornerShape(colors.buttonRadius),
                    border = BorderStroke(1.dp, colors.border),
                    colors = ButtonDefaults.outlinedButtonColors(contentColor = colors.foreground),
                ) {
                    Icon(Icons.Outlined.Cloud, contentDescription = null, modifier = Modifier.size(16.dp))
                    Spacer(modifier = Modifier.width(5.dp))
                    Text(
                        text = strings.addCloudBtn,
                        style = MaterialTheme.typography.labelMedium,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }

                OutlinedButton(
                    onClick = {
                        showAddForm = !showAddForm
                        actionError = null
                    },
                    enabled = !busyAction,
                    modifier = Modifier.weight(1f),
                    shape = RoundedCornerShape(colors.buttonRadius),
                    border = BorderStroke(1.dp, if (showAddForm) colors.accent else colors.border),
                    colors = ButtonDefaults.outlinedButtonColors(
                        contentColor = if (showAddForm) colors.accent else colors.foreground,
                    ),
                ) {
                    Icon(Icons.Outlined.Dns, contentDescription = null, modifier = Modifier.size(16.dp))
                    Spacer(modifier = Modifier.width(5.dp))
                    Text(
                        text = strings.addSelfHostedBtn,
                        style = MaterialTheme.typography.labelMedium,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }

            OutlinedButton(
                onClick = {
                    busyAction = true
                    actionError = null
                    scope.launch {
                        try {
                            onEnableLocal()
                            onDismiss()
                        } catch (e: Exception) {
                            actionError = e.message ?: e.javaClass.simpleName
                        } finally {
                            busyAction = false
                        }
                    }
                },
                enabled = !busyAction,
                modifier = Modifier.fillMaxWidth(),
                shape = RoundedCornerShape(colors.buttonRadius),
                border = BorderStroke(1.dp, colors.border),
                colors = ButtonDefaults.outlinedButtonColors(contentColor = colors.foreground),
            ) {
                Icon(Icons.Outlined.Storage, contentDescription = null, modifier = Modifier.size(16.dp))
                Spacer(modifier = Modifier.width(6.dp))
                Text(
                    text = if (hasLocal) strings.switchLocalBtn else strings.enableLocalBtn,
                    style = MaterialTheme.typography.labelLarge,
                )
            }

            // Expandable Self-Hosted form
            AnimatedVisibility(visible = showAddForm) {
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
                        Text(
                            text = strings.addSelfHostedHeading,
                            style = MaterialTheme.typography.titleSmall,
                            color = colors.foreground,
                        )
                        Row(
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            OutlinedTextField(
                                value = serverUrl,
                                onValueChange = {
                                    serverUrl = it
                                    probeResult = null
                                    actionError = null
                                },
                                modifier = Modifier.weight(1f),
                                singleLine = true,
                                label = { Text(strings.serverUrlLabel) },
                                placeholder = { Text(strings.serverUrlPlaceholder) },
                                shape = RoundedCornerShape(colors.buttonRadius),
                                colors = OutlinedTextFieldDefaults.colors(
                                    focusedBorderColor = colors.accent,
                                    unfocusedBorderColor = colors.fieldBorder,
                                    focusedContainerColor = colors.fieldBackground,
                                    unfocusedContainerColor = colors.fieldBackground,
                                ),
                            )
                            OutlinedButton(
                                onClick = {
                                    val raw = serverUrl.trim()
                                    if (raw.isEmpty() || probing) return@OutlinedButton
                                    probing = true
                                    probeResult = null
                                    actionError = null
                                    scope.launch {
                                        try {
                                            val res = ServerDiscovery.discover(raw, certPinTrust)
                                            probeResult = res
                                            if (res.ok && serverName.isBlank() && !res.siteName.isNullOrBlank()) {
                                                serverName = res.siteName.orEmpty()
                                            }
                                        } catch (e: Exception) {
                                            actionError = e.message ?: e.javaClass.simpleName
                                        } finally {
                                            probing = false
                                        }
                                    }
                                },
                                enabled = !probing && serverUrl.isNotBlank(),
                                shape = RoundedCornerShape(colors.buttonRadius),
                                modifier = Modifier.height(50.dp),
                            ) {
                                if (probing) {
                                    CircularProgressIndicator(modifier = Modifier.size(15.dp), strokeWidth = 2.dp)
                                } else {
                                    Text(strings.checkBtn)
                                }
                            }
                        }

                        OutlinedTextField(
                            value = serverName,
                            onValueChange = { serverName = it },
                            modifier = Modifier.fillMaxWidth(),
                            singleLine = true,
                            label = { Text(strings.displayNameLabel) },
                            placeholder = { Text(strings.displayNamePlaceholder) },
                            shape = RoundedCornerShape(colors.buttonRadius),
                            colors = OutlinedTextFieldDefaults.colors(
                                focusedBorderColor = colors.accent,
                                unfocusedBorderColor = colors.fieldBorder,
                                focusedContainerColor = colors.fieldBackground,
                                unfocusedContainerColor = colors.fieldBackground,
                            ),
                        )

                        probeResult?.let { res ->
                            StatusBanner(
                                isError = !res.ok,
                                isSuccess = res.ok,
                                title = if (res.ok) {
                                    strings.probeConnected(
                                        res.siteName.orEmpty().ifBlank { res.normalizedUrl },
                                        res.deploymentMode.orEmpty().ifBlank { "self_hosted" },
                                    )
                                } else {
                                    strings.probeWarning(res.error ?: "Unknown error")
                                },
                                subtitle = if (res.ok && !res.serverVersion.isNullOrBlank()) {
                                    strings.probeVersion(res.serverVersion.orEmpty())
                                } else {
                                    null
                                },
                            )
                        }

                        Button(
                            onClick = {
                                val raw = serverUrl.trim()
                                if (raw.isEmpty() || busyAction) return@Button
                                busyAction = true
                                actionError = null
                                scope.launch {
                                    try {
                                        val targetUrl = if (probeResult?.ok == true) probeResult!!.normalizedUrl else raw
                                        val finalName = serverName.trim()
                                            .ifEmpty { probeResult?.siteName?.trim().orEmpty() }
                                            .ifEmpty { targetUrl }
                                        onAddSelfHosted(finalName, targetUrl, probeResult)
                                        serverUrl = ""
                                        serverName = ""
                                        probeResult = null
                                        showAddForm = false
                                        onDismiss()
                                    } catch (e: Exception) {
                                        actionError = e.message ?: e.javaClass.simpleName
                                    } finally {
                                        busyAction = false
                                    }
                                }
                            },
                            enabled = !busyAction && serverUrl.isNotBlank(),
                            modifier = Modifier.fillMaxWidth(),
                            shape = RoundedCornerShape(colors.buttonRadius),
                            colors = ButtonDefaults.buttonColors(
                                containerColor = colors.accent,
                                contentColor = colors.accentForeground,
                            ),
                        ) {
                            Icon(Icons.Rounded.Check, contentDescription = null, modifier = Modifier.size(16.dp))
                            Spacer(modifier = Modifier.width(6.dp))
                            Text(if (busyAction) strings.addingBtn else strings.addWorkspaceBtn)
                        }
                    }
                }
            }

            actionError?.let { err ->
                StatusBanner(isError = true, isSuccess = false, title = err)
            }

            // Local Engine Status Row
            val engineStatusLabel = when {
                engineSnapshot.state == "starting" -> strings.engineStarting
                engineSnapshot.paused || engineSnapshot.state == "paused" -> strings.enginePaused
                engineSnapshot.state == "running" -> strings.engineRunning
                engineSnapshot.state == "error" || !engineSnapshot.error.isNullOrBlank() -> strings.engineError
                else -> strings.engineStopped
            }
            val dotColor = when {
                engineSnapshot.state == "running" && !engineSnapshot.paused -> colors.success
                engineSnapshot.state == "error" || !engineSnapshot.error.isNullOrBlank() -> colors.danger
                else -> colors.muted
            }

            Surface(
                modifier = Modifier.fillMaxWidth(),
                shape = RoundedCornerShape(colors.buttonRadius),
                color = colors.surfaceSecondary,
                border = BorderStroke(1.dp, colors.separator),
            ) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 12.dp, vertical = 10.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    Row(
                        modifier = Modifier.weight(1f),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Box(
                            modifier = Modifier
                                .size(8.dp)
                                .background(dotColor, CircleShape),
                        )
                        Column {
                            Text(
                                text = strings.localEngineSection,
                                style = MaterialTheme.typography.labelMedium,
                                color = colors.foreground,
                            )
                            Text(
                                text = if (engineSnapshot.port > 0) {
                                    "$engineStatusLabel · 127.0.0.1:${engineSnapshot.port}"
                                } else {
                                    engineStatusLabel
                                },
                                style = TabularMonoStyle.copy(fontSize = 11.sp),
                                color = colors.muted,
                            )
                        }
                    }

                    OutlinedButton(
                        onClick = {
                            busyAction = true
                            scope.launch {
                                try {
                                    onRestartEngine()
                                } catch (e: Exception) {
                                    actionError = e.message ?: e.javaClass.simpleName
                                } finally {
                                    busyAction = false
                                }
                            }
                        },
                        enabled = !busyAction,
                        shape = RoundedCornerShape(colors.buttonRadius),
                        border = BorderStroke(1.dp, colors.separator),
                    ) {
                        Icon(Icons.Outlined.Refresh, contentDescription = null, modifier = Modifier.size(15.dp))
                        Spacer(modifier = Modifier.width(4.dp))
                        Text(strings.restartEngineBtn, style = MaterialTheme.typography.labelSmall)
                    }
                }
            }

            HorizontalDivider(color = colors.separator)

            // Prominent Migrate Web -> Local button (shown when any remote workspace exists)
            if (hasRemote) {
                Surface(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(colors.buttonRadius))
                        .clickable {
                            onDismiss()
                            onOpenMigration()
                        },
                    shape = RoundedCornerShape(colors.buttonRadius),
                    color = colors.accentSoft,
                    border = BorderStroke(1.dp, colors.accent.copy(alpha = 0.4f)),
                ) {
                    Row(
                        modifier = Modifier.padding(14.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        Icon(
                            imageVector = Icons.Outlined.Download,
                            contentDescription = null,
                            tint = colors.accent,
                            modifier = Modifier.size(20.dp),
                        )
                        Column(modifier = Modifier.weight(1f)) {
                            Text(
                                text = strings.migrateWebToLocalBtn,
                                style = MaterialTheme.typography.titleSmall,
                                color = colors.foreground,
                            )
                            Text(
                                text = strings.migrateWebToLocalHint,
                                style = MaterialTheme.typography.bodySmall,
                                color = colors.muted,
                            )
                        }
                    }
                }
            }

            // Client Settings button
            Button(
                onClick = {
                    onDismiss()
                    onOpenSettings()
                },
                modifier = Modifier
                    .fillMaxWidth()
                    .height(44.dp),
                shape = RoundedCornerShape(colors.buttonRadius),
                colors = ButtonDefaults.buttonColors(
                    containerColor = colors.surfaceTertiary,
                    contentColor = colors.foreground,
                ),
            ) {
                Icon(Icons.Outlined.Settings, contentDescription = null, modifier = Modifier.size(18.dp))
                Spacer(modifier = Modifier.width(8.dp))
                Text(strings.clientSettingsBtn, style = MaterialTheme.typography.labelLarge)
            }
        }
    }

    pendingDelete?.let { target ->
        AlertDialog(
            onDismissRequest = { pendingDelete = null },
            containerColor = colors.surface,
            title = {
                Text(
                    text = strings.deleteWorkspaceTitle,
                    style = MaterialTheme.typography.titleMedium,
                    color = colors.foreground,
                )
            },
            text = {
                Text(
                    text = strings.deleteWorkspaceBody(target.name),
                    style = MaterialTheme.typography.bodyMedium,
                    color = colors.muted,
                )
            },
            confirmButton = {
                Button(
                    onClick = {
                        pendingDelete = null
                        busyAction = true
                        actionError = null
                        scope.launch {
                            try {
                                onDeleteWorkspace(target)
                            } catch (e: Exception) {
                                actionError = e.message ?: e.javaClass.simpleName
                            } finally {
                                busyAction = false
                            }
                        }
                    },
                    shape = RoundedCornerShape(colors.buttonRadius),
                    colors = ButtonDefaults.buttonColors(
                        containerColor = colors.danger,
                        contentColor = colors.dangerForeground,
                    ),
                ) {
                    Text(strings.deleteWorkspaceConfirm)
                }
            },
            dismissButton = {
                TextButton(onClick = { pendingDelete = null }) {
                    Text(strings.cancel, color = colors.foreground)
                }
            },
        )
    }
}
