package dev.bryfo.mobile.ui

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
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
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Security
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import dev.bryfo.mobile.workspace.CertPromptRequest

@Composable
fun CertPromptDialog(
    request: CertPromptRequest,
    strings: BryfoStrings,
    onReject: () -> Unit,
    onTrust: () -> Unit,
) {
    val colors = BryfoThemeTokens.colors

    Dialog(
        onDismissRequest = onReject,
        properties = DialogProperties(
            dismissOnBackPress = true,
            dismissOnClickOutside = false,
            usePlatformDefaultWidth = false,
        ),
    ) {
        Surface(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 20.dp),
            shape = RoundedCornerShape(colors.cardRadius),
            color = colors.surface,
            border = BorderStroke(colors.borderWidth, colors.border),
            shadowElevation = 6.dp,
        ) {
            Column(
                modifier = Modifier.padding(20.dp),
            ) {
                Row(
                    verticalAlignment = Alignment.Top,
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    Box(
                        modifier = Modifier
                            .size(38.dp)
                            .background(
                                color = colors.warningSoft,
                                shape = RoundedCornerShape(10.dp),
                            ),
                        contentAlignment = Alignment.Center,
                    ) {
                        Icon(
                            imageVector = Icons.Outlined.Security,
                            contentDescription = null,
                            tint = colors.warning,
                            modifier = Modifier.size(20.dp),
                        )
                    }

                    Column(modifier = Modifier.weight(1f)) {
                        Text(
                            text = strings.certTitle(request.hostPort),
                            style = MaterialTheme.typography.titleMedium,
                            color = colors.foreground,
                        )
                        Spacer(modifier = Modifier.height(4.dp))
                        Text(
                            text = strings.certDesc("TLS_UNTRUSTED"),
                            style = MaterialTheme.typography.bodySmall,
                            color = colors.muted,
                        )
                    }
                }

                Spacer(modifier = Modifier.height(16.dp))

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
                        CertDetailRow(label = strings.certSubject, value = request.subject)
                        CertDetailRow(label = strings.certIssuer, value = request.issuer)
                        CertDetailRow(
                            label = strings.certFingerprint,
                            value = request.fingerprintSha256,
                            emphasize = true,
                        )
                    }
                }

                Spacer(modifier = Modifier.height(18.dp))

                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(10.dp, Alignment.End),
                ) {
                    OutlinedButton(
                        onClick = onReject,
                        shape = RoundedCornerShape(colors.buttonRadius),
                        border = BorderStroke(1.dp, colors.border),
                        colors = ButtonDefaults.outlinedButtonColors(contentColor = colors.foreground),
                    ) {
                        Text(text = strings.certRejectBtn, style = MaterialTheme.typography.labelLarge)
                    }
                    Button(
                        onClick = onTrust,
                        shape = RoundedCornerShape(colors.buttonRadius),
                        colors = ButtonDefaults.buttonColors(
                            containerColor = colors.accent,
                            contentColor = colors.accentForeground,
                        ),
                    ) {
                        Text(text = strings.certTrustBtn, style = MaterialTheme.typography.labelLarge)
                    }
                }
            }
        }
    }
}

@Composable
private fun CertDetailRow(
    label: String,
    value: String,
    emphasize: Boolean = false,
) {
    val colors = BryfoThemeTokens.colors
    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
        Text(
            text = label,
            style = MaterialTheme.typography.labelSmall,
            color = colors.muted,
        )
        Text(
            text = value.ifBlank { "—" },
            style = TabularMonoStyle.copy(
                fontSize = 11.sp,
                lineHeight = 16.sp,
                fontWeight = if (emphasize) FontWeight.SemiBold else FontWeight.Normal,
            ),
            color = colors.foreground,
        )
    }
}
