// SPDX-License-Identifier: GPL-3.0-or-later
package io.github.leggerezza.protonnode.ui.screens

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.os.Build
import android.view.WindowManager
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.Button
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.FilterChip
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.activity.compose.LocalActivity
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.pointer.PointerEventType
import androidx.compose.ui.input.pointer.isSecondaryPressed
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import io.github.leggerezza.protonnode.R
import io.github.leggerezza.protonnode.core.LogExport
import io.github.leggerezza.protonnode.core.LogLevel
import io.github.leggerezza.protonnode.core.classifyLogLine
import io.github.leggerezza.protonnode.ui.NodeViewModel

@Composable
fun LogsScreen(vm: NodeViewModel) {
    // PROMPT.md: the log screen must not be screenshottable (tokens can appear in
    // a mid-write line even though finished lines are redacted).
    val activity = LocalActivity.current
    DisposableEffect(activity) {
        activity?.window?.addFlags(WindowManager.LayoutParams.FLAG_SECURE)
        onDispose { activity?.window?.clearFlags(WindowManager.LayoutParams.FLAG_SECURE) }
    }
    val logs by vm.logs.collectAsStateWithLifecycle()
    val status by vm.status.collectAsStateWithLifecycle()
    val session by vm.session.collectAsStateWithLifecycle()
    val mode by vm.mode.collectAsStateWithLifecycle()
    val transport by vm.transport.collectAsStateWithLifecycle()
    val mtu by vm.mtu.collectAsStateWithLifecycle()
    val ipv6 by vm.ipv6.collectAsStateWithLifecycle()
    val excluded by vm.excludedCountries.collectAsStateWithLifecycle()
    val context = LocalContext.current
    var savedAt by remember { mutableStateOf("") }
    var savedUri by remember { mutableStateOf<android.net.Uri?>(null) }
    val security by vm.security.collectAsStateWithLifecycle()
    val diagnostics by vm.diagnostics.collectAsStateWithLifecycle()
    LaunchedEffect(Unit) {
        vm.refreshSecurity()
        vm.refreshDiagnostics()
    }
    val firstFocus =
        remember {
            androidx.compose.ui.focus
                .FocusRequester()
        }
    val settings =
        remember(mode, transport, mtu, ipv6, excluded) {
            listOf(
                "mode" to mode,
                "transport" to transport,
                "mtu" to mtu.toString(),
                "ipv6" to ipv6.toString(),
                "excludedCountries" to excluded.joinToString(","),
            )
        }

    // Reading the ring is cheap but not free; entering the screen repeatedly (or a
    // quick tab bounce) must not hammer the core.
    LaunchedEffect(Unit) {
        if (LogAutoRefresh.due()) vm.loadLogs()
        firstFocus.requestFocus()
    }
    // While the screen stays open the ring is re-read at the same 15 s cadence, so
    // new lines keep arriving without the user pressing Refresh.
    LaunchedEffect(Unit) {
        while (true) {
            kotlinx.coroutines.delay(AUTO_REFRESH_MS)
            if (LogAutoRefresh.due()) vm.loadLogs()
        }
    }

    val allLines = remember(logs) { logs.split("\n").filter { it.isNotBlank() } }
    var filter by remember { mutableStateOf<LogLevel?>(null) }
    val lines =
        remember(allLines, filter) {
            if (filter == null) allLines else allLines.filter { classifyLogLine(it) == filter }
        }
    val counts =
        remember(allLines) {
            LogLevel.entries.associateWith { level -> allLines.count { classifyLogLine(it) == level } }
        }

    // The newest line is the interesting one: open at the bottom and follow it.
    val listState = rememberLazyListState()
    LaunchedEffect(lines.size) {
        if (lines.isNotEmpty()) listState.scrollToItem(lines.lastIndex)
    }

    Column(Modifier.fillMaxSize().padding(24.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            Button(onClick = { vm.loadLogs() }, modifier = Modifier.focusRequester(firstFocus)) {
                Text(stringResource(R.string.logs_refresh))
            }
            OutlinedButton(onClick = {
                val clipboard = context.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
                clipboard.setPrimaryClip(ClipData.newPlainText("proton logs", logs))
            }) { Text(stringResource(R.string.logs_copy)) }
            OutlinedButton(onClick = { shareReport(context, status, session, settings, logs, security, diagnostics) }) {
                Text(stringResource(R.string.logs_share))
            }
            OutlinedButton(onClick = {
                val report = LogExport.build(context, status, session, settings, logs, security, diagnostics)
                savedAt = LogExport.saveToDownloads(context, report) ?: ""
                savedUri = LogExport.lastSavedUri
            }) { Text(stringResource(R.string.logs_save)) }
        }
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            FilterChip(
                selected = filter == null,
                onClick = { filter = null },
                label = { Text(stringResource(R.string.logs_filter_all) + " " + allLines.size) },
            )
            LogLevel.entries.forEach { level ->
                FilterChip(
                    selected = filter == level,
                    onClick = { filter = if (filter == level) null else level },
                    label = { Text(level.label + " " + (counts[level] ?: 0)) },
                )
            }
        }
        if (savedAt.isNotEmpty()) {
            Text(
                stringResource(R.string.logs_saved, savedAt),
                style = MaterialTheme.typography.labelSmall,
                color = MaterialTheme.colorScheme.primary,
                modifier =
                    Modifier.clickable {
                        savedUri?.let { uri ->
                            val open =
                                Intent(Intent.ACTION_VIEW).apply {
                                    setDataAndType(uri, "text/plain")
                                    addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                                }
                            runCatching { context.startActivity(open) }.onFailure {
                                // No file manager wants the content URI: fall back to the
                                // Downloads collection so the user still lands there.
                                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                                    runCatching {
                                        context.startActivity(
                                            Intent(Intent.ACTION_VIEW)
                                                .setData(android.provider.MediaStore.Downloads.EXTERNAL_CONTENT_URI),
                                        )
                                    }
                                }
                            }
                        }
                    },
            )
        }
        Text(
            stringResource(R.string.logs_secure_note),
            style = MaterialTheme.typography.labelSmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        if (lines.isEmpty()) {
            Text(stringResource(R.string.logs_empty), style = MaterialTheme.typography.bodyMedium)
        } else {
            var showMenu by remember { mutableStateOf(false) }
            var menuAt by remember { mutableStateOf(androidx.compose.ui.unit.IntOffset.Zero) }
            Box(
                Modifier
                    .weight(1f)
                    .fillMaxWidth()
                    .pointerInput(Unit) {
                        // Secondary (right) mouse button: our own menu at the pointer, since
                        // the platform toolbar lands wherever its provider says.
                        awaitPointerEventScope {
                            while (true) {
                                val event = awaitPointerEvent()
                                if (event.type == PointerEventType.Press && event.buttons.isSecondaryPressed) {
                                    val p0 = event.changes.first().position
                                    menuAt =
                                        androidx.compose.ui.unit
                                            .IntOffset(p0.x.toInt(), p0.y.toInt())
                                    showMenu = true
                                    event.changes.forEach { it.consume() }
                                }
                            }
                        }
                    },
            ) {
                // Long press offers the two actions that need the whole buffer; drag
                // selection inside the list keeps working through SelectionContainer.
                SelectionContainer {
                    LazyColumn(
                        Modifier
                            .fillMaxSize()
                            .pointerInput(Unit) {
                                detectTapGestures(onLongPress = { showMenu = true })
                            },
                        state = listState,
                    ) {
                        items(lines) { line ->
                            val level = classifyLogLine(line)
                            Text(
                                withLevel(line, level),
                                fontFamily = FontFamily.Monospace,
                                fontSize = 12.sp,
                                style = MaterialTheme.typography.bodySmall,
                                color =
                                    when (level) {
                                        LogLevel.ERROR -> MaterialTheme.colorScheme.error
                                        LogLevel.WARN -> MaterialTheme.colorScheme.tertiary
                                        LogLevel.INFO -> MaterialTheme.colorScheme.onSurface
                                    },
                                modifier = Modifier.padding(vertical = 1.dp),
                            )
                        }
                    }
                }
                val density = androidx.compose.ui.platform.LocalDensity.current
                DropdownMenu(
                    expanded = showMenu,
                    onDismissRequest = { showMenu = false },
                    offset =
                        androidx.compose.ui.unit.DpOffset(
                            with(density) { menuAt.x.toDp() },
                            with(density) { menuAt.y.toDp() },
                        ),
                ) {
                    DropdownMenuItem(
                        text = { Text(stringResource(R.string.logs_share)) },
                        onClick = {
                            showMenu = false
                            shareReport(context, status, session, settings, logs, security, diagnostics)
                        },
                    )
                    DropdownMenuItem(
                        text = { Text(stringResource(R.string.logs_select_all)) },
                        onClick = {
                            showMenu = false
                            val clipboard = context.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
                            clipboard.setPrimaryClip(ClipData.newPlainText("proton logs", logs))
                        },
                    )
                }
            }
        }
    }
}

/** Builds the diagnostic report, writes it to the cache and hands it to a share sheet. */
private fun shareReport(
    context: Context,
    status: io.github.leggerezza.protonnode.core.StatusSnapshot,
    session: io.github.leggerezza.protonnode.core.SessionInfo,
    settings: List<Pair<String, String>>,
    logs: String,
    security: String,
    diagnostics: String,
) {
    val report = LogExport.build(context, status, session, settings, logs, security)
    val file = LogExport.writeCacheFile(context, report)
    LogExport.share(context, file)
}

@Composable
private fun levelColor(level: LogLevel): Color =
    when (level) {
        LogLevel.ERROR -> MaterialTheme.colorScheme.error
        LogLevel.WARN -> MaterialTheme.colorScheme.tertiary
        LogLevel.INFO -> MaterialTheme.colorScheme.onSurfaceVariant
    }

/** "09:19:30.429 INFO core: …" - the level lives in the line, after the clock. */
private fun withLevel(
    line: String,
    level: LogLevel,
): String {
    val match = Regex("^(\\d{2}:\\d{2}:\\d{2}\\.\\d{3})\\s+(.*)$").find(line)
    return if (match != null) {
        match.groupValues[1] + " " + level.label + " " + match.groupValues[2]
    } else {
        level.label + " " + line
    }
}

private const val AUTO_REFRESH_MS = 15_000L

/** One automatic refresh per entry, at most every 15 seconds process-wide. */
private object LogAutoRefresh {
    private const val MIN_INTERVAL_MS = 15_000L
    private var lastAt = 0L

    fun due(): Boolean {
        val now = android.os.SystemClock.elapsedRealtime()
        if (now - lastAt < MIN_INTERVAL_MS) return false
        lastAt = now
        return true
    }
}
