// SPDX-License-Identifier: GPL-3.0-or-later
package io.github.leggerezza.protonnode.ui

import android.app.Application
import android.os.SystemClock
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import io.github.leggerezza.protonnode.core.CoreController
import io.github.leggerezza.protonnode.core.LoginDecision
import io.github.leggerezza.protonnode.core.LoginGate
import io.github.leggerezza.protonnode.core.SessionInfo
import io.github.leggerezza.protonnode.core.StatusSnapshot
import io.github.leggerezza.protonnode.core.decideLogin
import io.github.leggerezza.protonnode.core.looksRateLimited
import io.github.leggerezza.protonnode.data.Prefs
import io.github.leggerezza.protonnode.data.SessionStore
import io.github.leggerezza.protonnode.data.buildStartConfig
import io.github.leggerezza.protonnode.service.ProtonService
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch

/**
 * Single source of UI state. Every blocking call goes through CoreController
 * (PROMPT.md 5.2); this class only keeps Compose state and user intent.
 */
class NodeViewModel(
    private val app: Application,
) : AndroidViewModel(app) {
    private val prefs = Prefs(app)
    private val sessionStore = SessionStore(app)

    private val _status = MutableStateFlow(CoreController.lastStatus)
    val status: StateFlow<StatusSnapshot> = _status.asStateFlow()

    // Throughput is derived from two consecutive status snapshots; the UI needs a
    // rate, not just the cumulative counters the core reports.
    private val _rxRate = MutableStateFlow(0L)
    val rxRate: StateFlow<Long> = _rxRate.asStateFlow()
    private val _txRate = MutableStateFlow(0L)
    val txRate: StateFlow<Long> = _txRate.asStateFlow()
    private var lastSampleAt = 0L

    private val _session = MutableStateFlow(SessionInfo.signedOut)
    val session: StateFlow<SessionInfo> = _session.asStateFlow()

    private val loginGate = LoginGate()

    private val _loginUi = MutableStateFlow(LoginUi())
    val loginUi: StateFlow<LoginUi> = _loginUi.asStateFlow()

    private val _logs = MutableStateFlow("")
    val logs: StateFlow<String> = _logs.asStateFlow()

    private val _scanProgress = MutableStateFlow("")
    val scanProgress: StateFlow<String> = _scanProgress.asStateFlow()

    private val _scanResults = MutableStateFlow("")
    val scanResults: StateFlow<String> = _scanResults.asStateFlow()

    private val _servers = MutableStateFlow("[]")
    val servers: StateFlow<String> = _servers.asStateFlow()

    private val _themeMode = MutableStateFlow(prefs.themeMode)
    val themeMode: StateFlow<String> = _themeMode.asStateFlow()

    private val _dynamicColor = MutableStateFlow(prefs.dynamicColor)
    val dynamicColor: StateFlow<Boolean> = _dynamicColor.asStateFlow()

    private val _mode = MutableStateFlow(prefs.mode)
    val mode: StateFlow<String> = _mode.asStateFlow()

    private val _preferredServer = MutableStateFlow(prefs.preferredServer)
    val preferredServer: StateFlow<String> = _preferredServer.asStateFlow()

    private val _preferredCountry = MutableStateFlow(prefs.preferredCountry)
    val preferredCountry: StateFlow<String> = _preferredCountry.asStateFlow()

    private val _gameLock = MutableStateFlow(prefs.gameLock)
    val gameLock: StateFlow<Boolean> = _gameLock.asStateFlow()

    private val _disclaimerAccepted = MutableStateFlow(prefs.disclaimerAccepted)
    val disclaimerAccepted: StateFlow<Boolean> = _disclaimerAccepted.asStateFlow()

    private val _transport = MutableStateFlow(prefs.transport)
    val transport: StateFlow<String> = _transport.asStateFlow()

    private val _ipv6 = MutableStateFlow(prefs.ipv6)
    val ipv6: StateFlow<Boolean> = _ipv6.asStateFlow()

    private val _excludedCountries = MutableStateFlow(parseExcluded(prefs.excludedCountries))
    val excludedCountries: StateFlow<Set<String>> = _excludedCountries.asStateFlow()

    private val _mtu = MutableStateFlow(prefs.mtu)
    val mtu: StateFlow<Int> = _mtu.asStateFlow()

    private val _autostart = MutableStateFlow(prefs.autoStart)
    val autostart: StateFlow<Boolean> = _autostart.asStateFlow()

    private val _apiDns = MutableStateFlow(prefs.apiDns)
    val apiDns: StateFlow<String> = _apiDns.asStateFlow()

    init {
        viewModelScope.launch {
            CoreController.ensureInit(app)
            refreshStatus()
            refreshSession()
            loadServers()
        }
    }

    fun refreshAll() {
        viewModelScope.launch {
            refreshStatus()
            refreshSession()
        }
    }

    private suspend fun refreshStatus() {
        val next = CoreController.status()
        val now = SystemClock.elapsedRealtime()
        val prev = _status.value
        val dt = now - lastSampleAt
        if (lastSampleAt > 0 && dt in 200..10_000 && next.uptimeSec >= prev.uptimeSec) {
            _rxRate.value = ((next.rxBytes - prev.rxBytes).coerceAtLeast(0) * 1000 / dt)
            _txRate.value = ((next.txBytes - prev.txBytes).coerceAtLeast(0) * 1000 / dt)
        } else {
            _rxRate.value = 0
            _txRate.value = 0
        }
        lastSampleAt = now
        _status.value = next
    }

    /** Called by the screens that show live numbers; cheap and safe to call often. */
    suspend fun refreshDiagnostics() {
        _diagnostics.value = CoreController.diagnosticsState()
    }

    suspend fun refreshSecurity(measure: Boolean = false) {
        _security.value = if (measure) CoreController.measureSecurity() else CoreController.securityState()
    }

    fun tick() {
        viewModelScope.launch {
            refreshStatus()
            maybeSuggestBetter()
        }
    }

    private suspend fun refreshSession() {
        _session.value = SessionInfo.from(CoreController.sessionState())
    }

    private val _security = MutableStateFlow("{}")
    val security: StateFlow<String> = _security.asStateFlow()
    private val _diagnostics = MutableStateFlow("{}")
    val diagnostics: StateFlow<String> = _diagnostics.asStateFlow()

    private val _measuring = MutableStateFlow(false)
    val measuring: StateFlow<Boolean> = _measuring.asStateFlow()

    /** Probes the current scope with L1 and refreshes the list with the numbers. */
    fun measureLatencies(scope: String = "all") {
        if (_measuring.value) return
        _measuring.value = true
        viewModelScope.launch {
            runCatching { CoreController.measureLatencies(scope) }
            _servers.value = CoreController.listServers("", false)
            _measuring.value = false
        }
    }

    fun loadServers() {
        viewModelScope.launch {
            _servers.value = CoreController.listServers("", false)
        }
    }

    fun loadLogs(lines: Int = 300) {
        viewModelScope.launch { _logs.value = CoreController.recentLogs(lines) }
    }

    fun connect() {
        // A second Start while the node is already connecting spawns another scan and
        // another attempt tree; ignore it instead of fighting itself.
        if (status.value.isRunning) return
        // The service owns the node; the UI only expresses intent (P4).
        ProtonService.start(app, configJson())
        prefs.wantRunning = true
        viewModelScope.launch {
            kotlinx.coroutines.delay(300)
            refreshStatus()
        }
    }

    fun disconnect() {
        ProtonService.stop(app)
        prefs.wantRunning = false
        viewModelScope.launch {
            kotlinx.coroutines.delay(300)
            refreshStatus()
        }
    }

    private fun configJson(): String =
        buildStartConfig(
            mode = prefs.mode,
            gameLock = prefs.gameLock,
            server = prefs.preferredServer,
            country = prefs.preferredCountry,
            mtu = prefs.mtu,
            transport = prefs.transport,
            ipv6 = prefs.ipv6,
            excludedCountries = prefs.excludedCountries,
        )

    fun setThemeMode(value: String) {
        prefs.themeMode = value
        _themeMode.value = value
    }

    fun setDynamicColor(value: Boolean) {
        prefs.dynamicColor = value
        _dynamicColor.value = value
    }

    fun setMode(value: String) {
        prefs.mode = value
        _mode.value = value
    }

    /** Pins one logical server ("" clears it and returns to automatic selection). */
    fun selectServer(
        name: String,
        country: String,
    ) {
        val next = if (prefs.preferredServer == name) "" else name
        prefs.preferredServer = next
        _preferredServer.value = next
        if (next.isNotEmpty()) {
            prefs.preferredCountry = ""
            _preferredCountry.value = ""
        } else if (country.isNotEmpty()) {
            // Deselecting falls back to the country, which is still a choice.
            prefs.preferredCountry = country
            _preferredCountry.value = country
        }
    }

    fun selectCountry(country: String) {
        val next = if (prefs.preferredCountry == country) "" else country
        prefs.preferredCountry = next
        _preferredCountry.value = next
        if (next.isNotEmpty()) {
            prefs.preferredServer = ""
            _preferredServer.value = ""
        }
    }

    /**
     * Applies a typed two-letter country code. Returns false when the input is
     * not two letters, so the settings screen can show the reason.
     */
    fun setCountryCode(raw: String): Boolean {
        val code =
            io.github.leggerezza.protonnode.data
                .normalizeCountryCode(raw) ?: return false
        prefs.preferredCountry = code
        _preferredCountry.value = code
        if (code.isNotEmpty()) {
            prefs.preferredServer = ""
            _preferredServer.value = ""
        }
        return true
    }

    fun acceptDisclaimer() {
        prefs.disclaimerAccepted = true
        _disclaimerAccepted.value = true
    }

    fun setTransport(value: String) {
        val effective = if (value == "udp") "udp" else "stealth"
        prefs.transport = effective
        _transport.value = effective
    }

    fun setIpv6(enabled: Boolean) {
        prefs.ipv6 = enabled
        _ipv6.value = enabled
    }

    /** Adds or removes one exit country from the never-connect list. */
    fun toggleExcludedCountry(code: String) {
        val upper = code.trim().uppercase()
        if (upper.isEmpty()) return
        val next = _excludedCountries.value.toMutableSet()
        if (!next.add(upper)) next.remove(upper)
        val sorted = next.sorted()
        prefs.excludedCountries = sorted.joinToString(",")
        _excludedCountries.value = sorted.toSet()
    }

    /** 1200 is the safe floor over a TCP carrier; 1420 is the usual WireGuard value. */
    fun setMtu(value: Int) {
        val clamped = value.coerceIn(1200, 1420)
        prefs.mtu = clamped
        _mtu.value = clamped
    }

    fun clearSelection() {
        prefs.preferredServer = ""
        prefs.preferredCountry = ""
        _preferredServer.value = ""
        _preferredCountry.value = ""
    }

    fun setGameLock(value: Boolean) {
        prefs.gameLock = value
        _gameLock.value = value
    }

    fun setAutostart(value: Boolean) {
        prefs.autoStart = value
        _autostart.value = value
    }

    fun setApiDns(value: String) {
        prefs.apiDns = value
        _apiDns.value = value
        viewModelScope.launch { CoreController.setApiDns(value) }
    }

    fun setSession(json: String): Result<Unit> {
        sessionStore.save(json)
        val result =
            kotlinx.coroutines.runBlocking {
                runCatching { CoreController.setSession(json) }.getOrElse { Result.failure(it) }
            }
        viewModelScope.launch { refreshSession() }
        return result
    }

    /**
     * Sign in. A verified local session short-circuits the whole thing: no
     * request is sent, the user is told they are already signed in. Failures
     * start a cooldown so a frustrated double-tap cannot get the account
     * rate limited by Proton.
     */
    fun signIn(
        email: String,
        password: String,
        totp: String,
    ) {
        val now = System.currentTimeMillis()
        when (
            decideLogin(
                info = _session.value,
                busy = _loginUi.value.busy,
                cooldownRemainingMs = loginGate.remainingMs(now),
                email = email,
                password = password,
            )
        ) {
            LoginDecision.ALREADY_SIGNED_IN -> {
                _loginUi.value = LoginUi(kind = LoginMessageKind.ALREADY_SIGNED_IN, detail = _session.value.email)
                return
            }
            LoginDecision.COOLDOWN -> {
                _loginUi.value =
                    LoginUi(
                        kind = LoginMessageKind.COOLDOWN,
                        seconds = loginGate.remainingMs(now) / 1000,
                    )
                return
            }
            LoginDecision.MISSING_FIELDS -> {
                _loginUi.value = LoginUi(kind = LoginMessageKind.MISSING_FIELDS)
                return
            }
            LoginDecision.PROCEED -> Unit
        }
        viewModelScope.launch {
            _loginUi.value = LoginUi(busy = true)
            val result = CoreController.login(email.trim(), password, totp.trim())
            if (result.isSuccess) {
                CoreController.persistSession(sessionStore)
                loginGate.onSuccess()
                refreshSession()
                _loginUi.value =
                    LoginUi(
                        kind = LoginMessageKind.SUCCESS,
                        detail = _session.value.email.ifEmpty { email.trim() },
                    )
            } else {
                val reason = result.exceptionOrNull()?.message ?: "login failed"
                val wait = loginGate.onFailure(System.currentTimeMillis(), looksRateLimited(reason))
                _loginUi.value = LoginUi(kind = LoginMessageKind.FAILED, detail = reason)
                _loginUi.value = _loginUi.value.copy(seconds = wait / 1000)
            }
        }
    }

    /** Explicitly asks Proton whether the stored session still works. */
    fun verifySession() {
        if (_loginUi.value.busy) return
        viewModelScope.launch {
            _loginUi.value = LoginUi(busy = true)
            val result = CoreController.verifySession()
            refreshSession()
            _loginUi.value =
                if (result.isSuccess) {
                    if (_session.value.isExpired) {
                        LoginUi(kind = LoginMessageKind.FAILED, detail = _session.value.authError)
                    } else {
                        LoginUi(kind = LoginMessageKind.VERIFIED, detail = _session.value.email)
                    }
                } else {
                    LoginUi(kind = LoginMessageKind.FAILED, detail = result.exceptionOrNull()?.message ?: "?")
                }
        }
    }

    fun logout() {
        sessionStore.clear()
        viewModelScope.launch {
            runCatching { CoreController.logout() }
            refreshSession()
        }
    }

    private val _scanFinishedAt = MutableStateFlow(0L)
    val scanFinishedAt: StateFlow<Long> = _scanFinishedAt.asStateFlow()

    private val _suggestion = MutableStateFlow<String?>(null)
    val suggestion: StateFlow<String?> = _suggestion.asStateFlow()
    private var suggestedFor = ""

    /** Stores the HV3 token and retries the sign-in with it attached. */
    /** Where the core writes node.log and its gzip archives. */
    val logDir: String get() = java.io.File(app.filesDir, "logs").absolutePath

    /** Android/data mirror, so a file manager can reach the history. */
    val externalLogDir: String
        get() = app.getExternalFilesDir("logs")?.absolutePath ?: logDir

    fun clearCertPins() {
        viewModelScope.launch { CoreController.clearCertPins() }
    }

    fun configureLogs() {
        viewModelScope.launch { CoreController.setLogDir(logDir) }
    }

    fun clearLogs() {
        viewModelScope.launch {
            CoreController.clearLogs()
            loadLogs()
        }
    }

    /** Copies the on-disk log files next to the app's external files dir. */
    fun mirrorLogs(): Int {
        val from = java.io.File(logDir)
        val to = java.io.File(externalLogDir).apply { mkdirs() }
        if (!from.isDirectory) return 0
        var copied = 0
        from.listFiles()?.forEach { file ->
            if (file.isFile) {
                runCatching {
                    java.io.File(to, file.name).outputStream().use { out ->
                        file.inputStream().use { it.copyTo(out) }
                    }
                    copied++
                }
            }
        }
        return copied
    }

    fun setHumanVerification(
        token: String,
        tokenType: String,
        email: String,
        password: String,
        totp: String,
    ) {
        viewModelScope.launch {
            CoreController.setHumanVerification(token, tokenType.ifEmpty { "captcha" })
            // Retry immediately: the token is now attached to /auth.
            signIn(email, password, totp)
        }
    }

    fun setWebSession(cookie: String) {
        viewModelScope.launch {
            CoreController.setWebSession(cookie)
            refreshSession()
            refreshStatus()
        }
    }

    /** Switches to [name] and reconnects, keeping the choice as the new pin. */
    fun useServer(name: String) {
        if (name.isEmpty()) return
        prefs.preferredServer = name
        ProtonService.stop(app)
        ProtonService.start(app, configJson())
        _suggestion.value = null
    }

    private fun maybeSuggestBetter() {
        val st = status.value
        if (!st.isConnected || st.server.isEmpty() || st.server == suggestedFor) return
        suggestedFor = st.server
        viewModelScope.launch {
            val id = runCatching { CoreController.startScan("all", 16) }.getOrNull() ?: return@launch
            while (true) {
                if (!CoreController.scanProgress(id).contains("\"running\"")) break
                kotlinx.coroutines.delay(700)
            }
            val best =
                io.github.leggerezza.protonnode.ui.screens
                    .parseScanResults(CoreController.scanResults(id))
                    .filter { it.rttMs in 1..120 }
                    .minByOrNull { it.rttMs } ?: return@launch
            if (best.server != st.server) {
                _suggestion.value = best.server
            }
        }
    }

    fun startScan(scope: String) {
        viewModelScope.launch {
            val id = runCatching { CoreController.startScan(scope, 32) }.getOrNull()
            if (id.isNullOrEmpty()) {
                _scanProgress.value = "{\"state\":\"failed\",\"error\":\"could not start the scan\"}"
                return@launch
            }
            while (true) {
                val progress = CoreController.scanProgress(id)
                _scanProgress.value = progress
                val results = CoreController.scanResults(id)
                _scanResults.value = results
                val state = jsonString(progress, "state")
                if (state != "running") break
                kotlinx.coroutines.delay(500)
            }
        }
    }

    fun cancelScan() {
        viewModelScope.launch {
            val id = jsonString(_scanProgress.value, "scanId")
            if (id.isNotEmpty()) CoreController.cancelScan(id)
        }
    }

    fun lastScanJson(): String {
        var value = "{}"
        kotlinx.coroutines.runBlocking { value = CoreController.lastScanSummary() }
        return value
    }

    fun lastScanCached(): String = _scanResults.value

    companion object {
        /** Minimal JSON string reader so the UI does not depend on a parser library. */
        fun jsonString(
            json: String,
            key: String,
        ): String {
            val needle = "\"" + key + "\":"
            var i = json.indexOf(needle)
            if (i < 0) return ""
            i += needle.length
            while (i < json.length && json[i] == ' ') i++
            if (i >= json.length || json[i] != '"') return ""
            i++
            val sb = StringBuilder()
            while (i < json.length && json[i] != '"') {
                if (json[i] == '\\' && i + 1 < json.length) i++
                sb.append(json[i])
                i++
            }
            return sb.toString()
        }

        fun jsonInt(
            json: String,
            key: String,
        ): Long {
            val needle = "\"" + key + "\":"
            val i = json.indexOf(needle)
            if (i < 0) return 0
            var j = i + needle.length
            val start = j
            while (j < json.length && (json[j].isDigit() || json[j] == '-')) j++
            return json.substring(start, j).toLongOrNull() ?: 0
        }
    }
}

enum class LoginMessageKind { NONE, ALREADY_SIGNED_IN, MISSING_FIELDS, SUCCESS, FAILED, COOLDOWN, VERIFIED }

/** What the account section renders. */
data class LoginUi(
    val busy: Boolean = false,
    val kind: LoginMessageKind = LoginMessageKind.NONE,
    val detail: String = "",
    val seconds: Long = 0,
)

/** Parses the comma separated exclusion list into ISO codes. */
fun parseExcluded(raw: String): Set<String> =
    raw
        .split(',')
        .map { it.trim().uppercase() }
        .filter { it.isNotEmpty() }
        .toSet()
