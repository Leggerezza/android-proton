// SPDX-License-Identifier: GPL-3.0-or-later
package io.github.leggerezza.protonnode.ui

// Protocol adapted from ProtonMail/protoncore_android (GPL-3.0):
//   human-verification/.../ui/hv3/HV3DialogFragment.kt
//   - page: "<hv3Url>?embed=true&token=<token>&methods=captcha&darkMode=<bool>"
//   - bridge: webView.addJavascriptInterface(..., "AndroidInterface")
//   - the page calls AndroidInterface.dispatch("{type, payload:{token, type}}")

import android.app.Activity
import android.content.Intent
import android.net.Uri
import android.os.Bundle
import android.webkit.JavascriptInterface
import android.webkit.WebChromeClient
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import io.github.leggerezza.protonnode.BuildConfig
import org.json.JSONObject

/** HV3 challenge: the Proton page solves the captcha and hands back a token. */
// The HV3 page is served to desktop Chrome; the stock WebView UA gets a broken page.
const val CHROME_UA =
    "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
        "(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

class Hv3WebViewActivity : ComponentActivity() {
    companion object {
        const val EXTRA_BASE = "base"
        const val EXTRA_TOKEN = "token"
        const val EXTRA_METHODS = "methods"
        const val RESULT_TOKEN = "hv_token"
        const val RESULT_TYPE = "hv_type"
        const val DEFAULT_BASE = "https://verify.proton.me"

        /** Debug only: fires a synthetic success message to exercise the bridge. */
        const val EXTRA_SIMULATE = "simulate"
    }

    /** Proton verification pages only: https and a Proton-owned host. */
    private fun isAllowedVerificationBase(value: String): Boolean {
        val uri = Uri.parse(value)
        if (uri.scheme != "https") return false
        val host = uri.host?.lowercase() ?: return false
        return host == "verify.proton.me" ||
            host == "verify.protonmail.ch" ||
            host == "verify.protonvpn.com" ||
            host.endsWith(".proton.me")
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val requested = intent.getStringExtra(EXTRA_BASE) ?: DEFAULT_BASE
        // Only Proton's own verification origins are accepted. The activity is not
        // exported any more, but keeping this check means a future deep link or
        // intent cannot load arbitrary content into the WebView.
        val base = if (isAllowedVerificationBase(requested)) requested else DEFAULT_BASE
        val token = intent.getStringExtra(EXTRA_TOKEN).orEmpty()
        val methods = intent.getStringExtra(EXTRA_METHODS) ?: "captcha"
        val url =
            Uri
                .parse(base)
                .buildUpon()
                .appendQueryParameter("embed", "true")
                .appendQueryParameter("token", token)
                .appendQueryParameter("methods", methods)
                .appendQueryParameter("darkMode", "false")
                .build()
                .toString()
        // The self-test hook exists only in debug builds.
        val simulate = BuildConfig.DEBUG && intent.getBooleanExtra(EXTRA_SIMULATE, false)
        setContent {
            MaterialTheme {
                Hv3View(url, simulate) { hvToken, hvType ->
                    setResult(
                        Activity.RESULT_OK,
                        Intent().putExtra(RESULT_TOKEN, hvToken).putExtra(RESULT_TYPE, hvType),
                    )
                    finish()
                }
            }
        }
    }
}

/** Drops the query string: the verification URL carries the HV token there. */
private fun redactUrl(url: String): String = url.substringBefore('?')

@Composable
private fun Hv3View(
    url: String,
    simulate: Boolean,
    onSolved: (String, String) -> Unit,
) {
    var loadError by androidx.compose.runtime.remember { androidx.compose.runtime.mutableStateOf<String?>(null) }
    var reloadKey by androidx.compose.runtime.remember { androidx.compose.runtime.mutableStateOf(0) }
    Column(Modifier.fillMaxSize().padding(8.dp)) {
        loadError?.let { message ->
            androidx.compose.material3.Card(Modifier.fillMaxWidth().padding(8.dp)) {
                Column(Modifier.padding(12.dp)) {
                    Text(
                        "验证页加载失败：$message",
                        style = MaterialTheme.typography.bodySmall,
                    )
                    Text(
                        "如果一直无法加载，请改用手机热点等网络后重试（hCaptcha 的静态资源在当前网络可能不可达）。",
                        style = MaterialTheme.typography.labelSmall,
                    )
                    androidx.compose.material3.TextButton(
                        onClick = {
                            loadError = null
                            reloadKey++
                        },
                    ) { Text("重试 / Retry") }
                }
            }
        }
        Column(Modifier.weight(1f)) {
            AndroidView(
                modifier = Modifier.fillMaxSize(),
                factory = { ctx ->
                    WebView(ctx).apply {
                        if (simulate) {
                            android.os.Handler(android.os.Looper.getMainLooper()).postDelayed({
                                evaluateJavascript(
                                    "AndroidInterface.dispatch(JSON.stringify({type:'success'," +
                                        "payload:{type:'captcha',token:'SIMULATED-TOKEN'}}))",
                                    null,
                                )
                            }, 3000)
                        }
                        settings.javaScriptEnabled = true
                        settings.domStorageEnabled = true
                        settings.userAgentString = CHROME_UA
                        webChromeClient =
                            object : WebChromeClient() {
                                override fun onConsoleMessage(msg: android.webkit.ConsoleMessage?): Boolean {
                                    android.util.Log.i("Hv3", "console: " + msg?.message().orEmpty())
                                    return true
                                }
                            }
                        webViewClient =
                            object : WebViewClient() {
                                override fun onReceivedError(
                                    view: WebView,
                                    request: android.webkit.WebResourceRequest,
                                    error: android.webkit.WebResourceError,
                                ) {
                                    if (!request.isForMainFrame) return
                                    android.util.Log.w("Hv3", "main frame error: " + redactUrl(request.url.toString()))
                                    android.util.Log.w("Hv3", "page load failed: " + error.description)
                                    loadError = error.description?.toString() ?: "unknown error"
                                }

                                override fun onReceivedHttpError(
                                    view: WebView,
                                    request: android.webkit.WebResourceRequest,
                                    errorResponse: android.webkit.WebResourceResponse,
                                ) {
                                    if (request.isForMainFrame) {
                                        android.util.Log.w(
                                            "Hv3",
                                            "http " + errorResponse.statusCode + " for " + request.url,
                                        )
                                    }
                                }

                                override fun shouldOverrideUrlLoading(
                                    view: WebView,
                                    request: android.webkit.WebResourceRequest,
                                ): Boolean {
                                    val target = request.url.toString()
                                    android.util.Log.i("Hv3", "navigate: " + redactUrl(target))
                                    if (!target.startsWith("http")) {
                                        val token = request.url.getQueryParameter("token")
                                        if (!token.isNullOrEmpty()) {
                                            val type = request.url.getQueryParameter("type") ?: "captcha"
                                            android.os
                                                .Handler(android.os.Looper.getMainLooper())
                                                .post { onSolved(token, type) }
                                        }
                                        return true
                                    }
                                    return false
                                }

                                override fun onPageFinished(
                                    view: WebView,
                                    url: String,
                                ) {
                                    android.util.Log.i("Hv3", "page finished: " + url)
                                }
                            }
                        addJavascriptInterface(
                            object {
                                @JavascriptInterface
                                fun dispatch(response: String) {
                                    runCatching {
                                        val json = JSONObject(response)
                                        val payload = json.optJSONObject("payload") ?: return@runCatching
                                        val token = payload.optString("token")
                                        android.util.Log.i(
                                            "Hv3",
                                            "dispatch type=" + payload.optString("type") +
                                                " tokenLength=" + token.length,
                                        )
                                        if (token.isNotEmpty()) {
                                            val type = payload.optString("type").ifEmpty { "captcha" }
                                            android.os
                                                .Handler(
                                                    android.os.Looper.getMainLooper(),
                                                ).post { onSolved(token, type) }
                                        }
                                    }
                                }
                            },
                            "AndroidInterface",
                        )
                        loadUrl(url)
                        tag = reloadKey
                    }
                },
            )
        }
        Text(
            "完成验证后会自动返回",
            style = MaterialTheme.typography.labelSmall,
            modifier = Modifier.padding(8.dp),
        )
    }
}
