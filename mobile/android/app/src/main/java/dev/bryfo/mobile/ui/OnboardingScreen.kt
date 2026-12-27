package dev.bryfo.mobile.ui

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.expandVertically
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkVertically
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.systemBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.ArrowBack
import androidx.compose.material.icons.automirrored.rounded.ArrowForward
import androidx.compose.material.icons.outlined.Check
import androidx.compose.material.icons.outlined.Cloud
import androidx.compose.material.icons.outlined.Dns
import androidx.compose.material.icons.outlined.ErrorOutline
import androidx.compose.material.icons.outlined.Language
import androidx.compose.material.icons.outlined.Storage
import androidx.compose.material.icons.rounded.CheckCircle
import androidx.compose.material.icons.rounded.ExpandMore
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.OutlinedTextFieldDefaults
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import dev.bryfo.mobile.workspace.CertPinTrust
import dev.bryfo.mobile.workspace.DiscoveryResult
import dev.bryfo.mobile.workspace.ServerDiscovery
import kotlinx.coroutines.launch

private enum class OnboardingBusyTarget {
    CLOUD,
    SELF_HOSTED,
    LOCAL,
}

@Composable
fun OnboardingScreen(
    strings: BryfoStrings,
    canDismiss: Boolean,
    defaultCloudUrl: String,
    certPinTrust: CertPinTrust?,
    engineStarting: Boolean,
    engineError: String?,
    onToggleLang: () -> Unit,
    onDismiss: () -> Unit,
    onChooseCloud: suspend () -> Unit,
    onChooseSelfHosted: suspend (name: String, url: String, discovery: DiscoveryResult?) -> Unit,
    onChooseLocal: suspend () -> Unit,
) {
    val colors = BryfoThemeTokens.colors
    val scope = rememberCoroutineScope()
    val scrollState = rememberScrollState()

    var busyTarget by remember { mutableStateOf<OnboardingBusyTarget?>(null) }
    var cloudError by remember { mutableStateOf<String?>(null) }
    var localError by remember { mutableStateOf<String?>(null) }

    var selfHostedExpanded by remember { mutableStateOf(false) }
    var serverUrl by remember { mutableStateOf("") }
    var serverName by remember { mutableStateOf("") }
    var probing by remember { mutableStateOf(false) }
    var probeResult by remember { mutableStateOf<DiscoveryResult?>(null) }
    var selfHostedError by remember { mutableStateOf<String?>(null) }

    val isBusy = busyTarget != null
    val displayedLocalError = localError ?: engineError

    fun runProbe() {
        val raw = serverUrl.trim()
        if (raw.isEmpty() || probing) return
        probing = true
        probeResult = null
        selfHostedError = null
        scope.launch {
            try {
                val res = ServerDiscovery.discover(raw, certPinTrust)
                probeResult = res
                if (res.ok && serverName.isBlank() && !res.siteName.isNullOrBlank()) {
                    serverName = res.siteName.orEmpty()
                }
            } catch (e: Exception) {
                selfHostedError = e.message ?: e.javaClass.simpleName
            } finally {
                probing = false
            }
        }
    }

    fun submitSelfHosted() {
        val raw = serverUrl.trim()
        if (raw.isEmpty() || isBusy) return
        busyTarget = OnboardingBusyTarget.SELF_HOSTED
        selfHostedError = null
        scope.launch {
            try {
                val targetUrl = if (probeResult?.ok == true) probeResult!!.normalizedUrl else raw
                val finalName = serverName.trim()
                    .ifEmpty { probeResult?.siteName?.trim().orEmpty() }
                    .ifEmpty { targetUrl }
                onChooseSelfHosted(finalName, targetUrl, probeResult)
            } catch (e: Exception) {
                selfHostedError = e.message ?: e.javaClass.simpleName
            } finally {
                busyTarget = null
            }
        }
    }

    Column(
        modifier = Modifier
            .fillMaxSize()
            .background(colors.background)
            .systemBarsPadding()
            .imePadding(),
    ) {
        // Lightweight top bar with optional back and language toggle
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 12.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            if (canDismiss) {
                TextButton(
                    onClick = onDismiss,
                    shape = RoundedCornerShape(colors.buttonRadius),
                ) {
                    Icon(
                        imageVector = Icons.AutoMirrored.Rounded.ArrowBack,
                        contentDescription = null,
                        tint = colors.foreground,
                        modifier = Modifier.size(18.dp),
                    )
                    Spacer(modifier = Modifier.width(4.dp))
                    Text(
                        text = strings.onboardingBackBtn,
                        style = MaterialTheme.typography.labelLarge,
                        color = colors.foreground,
                    )
                }
            } else {
                Spacer(modifier = Modifier.width(1.dp))
            }

            Surface(
                modifier = Modifier.clickable(onClick = onToggleLang),
                shape = RoundedCornerShape(colors.buttonRadius),
                color = Color.Transparent,
            ) {
                Row(
                    modifier = Modifier.padding(horizontal = 10.dp, vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(5.dp),
                ) {
                    Icon(
                        imageVector = Icons.Outlined.Language,
                        contentDescription = null,
                        tint = colors.muted,
                        modifier = Modifier.size(16.dp),
                    )
                    Text(
                        text = strings.langToggleLabel,
                        style = MaterialTheme.typography.labelMedium,
                        color = colors.foreground,
                    )
                }
            }
        }

        Column(
            modifier = Modifier
                .weight(1f)
                .fillMaxWidth()
                .verticalScroll(scrollState)
                .padding(horizontal = 18.dp)
                .padding(top = 8.dp, bottom = 28.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            BryfoLogoMark(modifier = Modifier.size(48.dp))
            Spacer(modifier = Modifier.height(14.dp))
            Text(
                text = strings.onboardingTitle,
                style = MaterialTheme.typography.headlineSmall,
                color = colors.foreground,
                textAlign = TextAlign.Center,
            )
            Spacer(modifier = Modifier.height(6.dp))
            Text(
                text = strings.onboardingSubtitle,
                style = MaterialTheme.typography.bodyMedium,
                color = colors.muted,
                textAlign = TextAlign.Center,
            )

            Spacer(modifier = Modifier.height(22.dp))

            // Card 1: Bryfo Cloud
            OnboardingModeCard(
                icon = Icons.Outlined.Cloud,
                iconTint = colors.accent,
                title = strings.onboardingCloudTitle,
                tag = defaultCloudUrl.removePrefix("https://").removePrefix("http://").trimEnd('/'),
                bullets = strings.onboardingCloudBullets,
                error = cloudError,
                busy = busyTarget == OnboardingBusyTarget.CLOUD,
                enabled = !isBusy,
                busyLabel = strings.onboardingCloudConnecting,
                actionLabel = strings.onboardingCloudAction,
                primary = true,
                onClick = {
                    if (isBusy) return@OnboardingModeCard
                    busyTarget = OnboardingBusyTarget.CLOUD
                    cloudError = null
                    localError = null
                    scope.launch {
                        try {
                            onChooseCloud()
                        } catch (e: Exception) {
                            cloudError = e.message ?: e.javaClass.simpleName
                        } finally {
                            busyTarget = null
                        }
                    }
                },
            )

            Spacer(modifier = Modifier.height(12.dp))

            // Card 2: Self-Hosted Server (expandable form with live probe)
            Surface(
                modifier = Modifier.fillMaxWidth(),
                shape = RoundedCornerShape(colors.cardRadius),
                color = colors.surface,
                border = BorderStroke(
                    width = colors.borderWidth,
                    color = if (selfHostedExpanded) colors.accent else colors.border,
                ),
            ) {
                Column(modifier = Modifier.fillMaxWidth()) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clickable { selfHostedExpanded = !selfHostedExpanded }
                            .padding(16.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        Box(
                            modifier = Modifier
                                .size(38.dp)
                                .background(colors.surfaceSecondary, RoundedCornerShape(10.dp)),
                            contentAlignment = Alignment.Center,
                        ) {
                            Icon(
                                imageVector = Icons.Outlined.Dns,
                                contentDescription = null,
                                tint = colors.foreground,
                                modifier = Modifier.size(19.dp),
                            )
                        }

                        Column(modifier = Modifier.weight(1f)) {
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Text(
                                    text = strings.onboardingSelfHostedTitle,
                                    style = MaterialTheme.typography.titleMedium,
                                    color = colors.foreground,
                                )
                                NeutralTag(text = strings.onboardingSelfHostedTag)
                            }
                            Spacer(modifier = Modifier.height(3.dp))
                            Text(
                                text = strings.onboardingSelfHostedDesc,
                                style = MaterialTheme.typography.bodySmall,
                                color = colors.muted,
                            )
                        }

                        Icon(
                            imageVector = Icons.Rounded.ExpandMore,
                            contentDescription = null,
                            tint = colors.muted,
                            modifier = Modifier
                                .size(22.dp)
                                .rotate(if (selfHostedExpanded) 180f else 0f),
                        )
                    }

                    AnimatedVisibility(
                        visible = selfHostedExpanded,
                        enter = expandVertically() + fadeIn(),
                        exit = shrinkVertically() + fadeOut(),
                    ) {
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(start = 16.dp, end = 16.dp, bottom = 16.dp),
                            verticalArrangement = Arrangement.spacedBy(12.dp),
                        ) {
                            HorizontalDivider(color = colors.separator)

                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                OutlinedTextField(
                                    value = serverUrl,
                                    onValueChange = {
                                        serverUrl = it
                                        probeResult = null
                                        selfHostedError = null
                                    },
                                    modifier = Modifier.weight(1f),
                                    singleLine = true,
                                    label = { Text(strings.serverUrlLabel) },
                                    placeholder = { Text(strings.serverUrlPlaceholder) },
                                    keyboardOptions = KeyboardOptions(
                                        keyboardType = KeyboardType.Uri,
                                        imeAction = ImeAction.Next,
                                    ),
                                    keyboardActions = KeyboardActions(onNext = { runProbe() }),
                                    shape = RoundedCornerShape(colors.buttonRadius),
                                    colors = OutlinedTextFieldDefaults.colors(
                                        focusedBorderColor = colors.accent,
                                        unfocusedBorderColor = colors.fieldBorder,
                                        focusedContainerColor = colors.fieldBackground,
                                        unfocusedContainerColor = colors.fieldBackground,
                                    ),
                                )

                                OutlinedButton(
                                    onClick = ::runProbe,
                                    enabled = !probing && serverUrl.isNotBlank() && !isBusy,
                                    shape = RoundedCornerShape(colors.buttonRadius),
                                    border = BorderStroke(1.dp, colors.border),
                                    modifier = Modifier.height(50.dp),
                                ) {
                                    if (probing) {
                                        CircularProgressIndicator(
                                            modifier = Modifier.size(15.dp),
                                            strokeWidth = 2.dp,
                                            color = colors.accent,
                                        )
                                    } else {
                                        Text(
                                            text = strings.checkBtn,
                                            style = MaterialTheme.typography.labelLarge,
                                            color = colors.foreground,
                                        )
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
                                keyboardOptions = KeyboardOptions(imeAction = ImeAction.Done),
                                keyboardActions = KeyboardActions(onDone = { submitSelfHosted() }),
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

                            selfHostedError?.let { err ->
                                StatusBanner(isError = true, isSuccess = false, title = err)
                            }

                            Button(
                                onClick = ::submitSelfHosted,
                                enabled = !isBusy && serverUrl.isNotBlank(),
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .height(44.dp),
                                shape = RoundedCornerShape(colors.buttonRadius),
                                colors = ButtonDefaults.buttonColors(
                                    containerColor = colors.accent,
                                    contentColor = colors.accentForeground,
                                ),
                            ) {
                                if (busyTarget == OnboardingBusyTarget.SELF_HOSTED) {
                                    CircularProgressIndicator(
                                        modifier = Modifier.size(16.dp),
                                        strokeWidth = 2.dp,
                                        color = colors.accentForeground,
                                    )
                                    Spacer(modifier = Modifier.width(8.dp))
                                    Text(strings.onboardingSelfHostedConnecting)
                                } else {
                                    Text(strings.onboardingSelfHostedAction)
                                    Spacer(modifier = Modifier.width(6.dp))
                                    Icon(
                                        imageVector = Icons.AutoMirrored.Rounded.ArrowForward,
                                        contentDescription = null,
                                        modifier = Modifier.size(16.dp),
                                    )
                                }
                            }
                        }
                    }
                }
            }

            Spacer(modifier = Modifier.height(12.dp))

            // Card 3: Local Offline Mode (SQLite)
            OnboardingModeCard(
                icon = Icons.Outlined.Storage,
                iconTint = colors.foreground,
                title = strings.onboardingLocalTitle,
                tag = strings.onboardingLocalTag,
                bullets = strings.onboardingLocalBullets,
                error = displayedLocalError,
                busy = busyTarget == OnboardingBusyTarget.LOCAL || engineStarting,
                enabled = !isBusy,
                busyLabel = strings.onboardingLocalStarting,
                actionLabel = strings.onboardingLocalAction,
                primary = false,
                onClick = {
                    if (isBusy) return@OnboardingModeCard
                    busyTarget = OnboardingBusyTarget.LOCAL
                    localError = null
                    cloudError = null
                    scope.launch {
                        try {
                            onChooseLocal()
                        } catch (e: Exception) {
                            localError = e.message ?: e.javaClass.simpleName
                        } finally {
                            busyTarget = null
                        }
                    }
                },
            )
        }
    }
}

@Composable
private fun OnboardingModeCard(
    icon: ImageVector,
    iconTint: Color,
    title: String,
    tag: String,
    bullets: List<String>,
    error: String?,
    busy: Boolean,
    enabled: Boolean,
    busyLabel: String,
    actionLabel: String,
    primary: Boolean,
    onClick: () -> Unit,
) {
    val colors = BryfoThemeTokens.colors
    Surface(
        modifier = Modifier.fillMaxWidth(),
        shape = RoundedCornerShape(colors.cardRadius),
        color = colors.surface,
        border = BorderStroke(colors.borderWidth, colors.border),
    ) {
        Column(modifier = Modifier.padding(16.dp)) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Box(
                    modifier = Modifier
                        .size(38.dp)
                        .background(colors.surfaceSecondary, RoundedCornerShape(10.dp)),
                    contentAlignment = Alignment.Center,
                ) {
                    Icon(
                        imageVector = icon,
                        contentDescription = null,
                        tint = iconTint,
                        modifier = Modifier.size(19.dp),
                    )
                }

                Text(
                    text = title,
                    style = MaterialTheme.typography.titleMedium,
                    color = colors.foreground,
                    modifier = Modifier.weight(1f),
                )

                NeutralTag(text = tag)
            }

            Spacer(modifier = Modifier.height(12.dp))

            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                bullets.forEach { bullet ->
                    Row(
                        verticalAlignment = Alignment.Top,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Icon(
                            imageVector = Icons.Outlined.Check,
                            contentDescription = null,
                            tint = if (primary) colors.accent else colors.foreground,
                            modifier = Modifier
                                .padding(top = 2.dp)
                                .size(14.dp),
                        )
                        Text(
                            text = bullet,
                            style = MaterialTheme.typography.bodySmall,
                            color = colors.muted,
                        )
                    }
                }
            }

            Spacer(modifier = Modifier.height(14.dp))
            HorizontalDivider(color = colors.separator)
            Spacer(modifier = Modifier.height(12.dp))

            error?.let {
                StatusBanner(isError = true, isSuccess = false, title = it)
                Spacer(modifier = Modifier.height(10.dp))
            }

            if (primary) {
                Button(
                    onClick = onClick,
                    enabled = enabled,
                    modifier = Modifier
                        .fillMaxWidth()
                        .height(44.dp),
                    shape = RoundedCornerShape(colors.buttonRadius),
                    colors = ButtonDefaults.buttonColors(
                        containerColor = colors.accent,
                        contentColor = colors.accentForeground,
                    ),
                ) {
                    ModeButtonContent(
                        busy = busy,
                        busyLabel = busyLabel,
                        actionLabel = actionLabel,
                        tint = colors.accentForeground,
                    )
                }
            } else {
                OutlinedButton(
                    onClick = onClick,
                    enabled = enabled,
                    modifier = Modifier
                        .fillMaxWidth()
                        .height(44.dp),
                    shape = RoundedCornerShape(colors.buttonRadius),
                    border = BorderStroke(1.dp, colors.border),
                    colors = ButtonDefaults.outlinedButtonColors(contentColor = colors.foreground),
                ) {
                    ModeButtonContent(
                        busy = busy,
                        busyLabel = busyLabel,
                        actionLabel = actionLabel,
                        tint = colors.foreground,
                    )
                }
            }
        }
    }
}

@Composable
private fun ModeButtonContent(
    busy: Boolean,
    busyLabel: String,
    actionLabel: String,
    tint: Color,
) {
    if (busy) {
        CircularProgressIndicator(
            modifier = Modifier.size(16.dp),
            strokeWidth = 2.dp,
            color = tint,
        )
        Spacer(modifier = Modifier.width(8.dp))
        Text(text = busyLabel, style = MaterialTheme.typography.labelLarge, color = tint)
    } else {
        Text(text = actionLabel, style = MaterialTheme.typography.labelLarge, color = tint)
        Spacer(modifier = Modifier.width(6.dp))
        Icon(
            imageVector = Icons.AutoMirrored.Rounded.ArrowForward,
            contentDescription = null,
            tint = tint,
            modifier = Modifier.size(16.dp),
        )
    }
}

@Composable
internal fun NeutralTag(text: String) {
    val colors = BryfoThemeTokens.colors
    Surface(
        shape = RoundedCornerShape(6.dp),
        color = colors.surfaceSecondary,
    ) {
        Text(
            text = text,
            style = TabularMonoStyle.copy(fontSize = 11.sp, lineHeight = 14.sp),
            color = colors.muted,
            modifier = Modifier.padding(horizontal = 7.dp, vertical = 3.dp),
            maxLines = 1,
        )
    }
}

@Composable
internal fun StatusBanner(
    isError: Boolean,
    isSuccess: Boolean,
    title: String,
    subtitle: String? = null,
) {
    val colors = BryfoThemeTokens.colors
    val bg = when {
        isError -> colors.dangerSoft
        isSuccess -> colors.successSoft
        else -> colors.warningSoft
    }
    val fg = when {
        isError -> colors.danger
        isSuccess -> colors.success
        else -> colors.warning
    }
    val icon = if (isSuccess) Icons.Rounded.CheckCircle else Icons.Outlined.ErrorOutline

    Surface(
        modifier = Modifier.fillMaxWidth(),
        shape = RoundedCornerShape(colors.buttonRadius),
        color = bg,
    ) {
        Row(
            modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
            verticalAlignment = Alignment.Top,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Icon(
                imageVector = icon,
                contentDescription = null,
                tint = fg,
                modifier = Modifier
                    .padding(top = 1.dp)
                    .size(16.dp),
            )
            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(
                    text = title,
                    style = MaterialTheme.typography.bodySmall.copy(fontWeight = FontWeight.Medium),
                    color = fg,
                )
                if (!subtitle.isNullOrBlank()) {
                    Text(
                        text = subtitle,
                        style = TabularMonoStyle.copy(fontSize = 11.sp, lineHeight = 15.sp),
                        color = fg.copy(alpha = 0.9f),
                    )
                }
            }
        }
    }
}
