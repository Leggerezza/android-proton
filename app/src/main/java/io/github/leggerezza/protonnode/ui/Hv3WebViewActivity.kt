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
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import org.json.JSONObject

/** HV3 challenge: the Proton page solves the captcha and hands back a token. */
class Hv3WebViewActivity : ComponentActivity() {
    companion object {
        const val EXTRA_BASE = "base"
        const val EXTRA_TOKEN = "token"
        const val EXTRA_METHODS = "methods"
        const val RESULT_TOKEN = "hv_token"
        const val RESULT_TYPE = "hv_type"
        const val DEFAULT_BASE = "https://verify.proton.me"
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val base = intent.getStringExtra(EXTRA_BASE) ?: DEFAULT_BASE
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
        setContent {
            MaterialTheme {
                Hv3View(url) { hvToken, hvType ->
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

@Composable
private fun Hv3View(
    url: String,
    onSolved: (String, String) -> Unit,
) {
    Column(Modifier.fillMaxSize().padding(8.dp)) {
        Column(Modifier.weight(1f)) {
            AndroidView(
                modifier = Modifier.fillMaxSize(),
                factory = { ctx ->
                    WebView(ctx).apply {
                        settings.javaScriptEnabled = true
                        settings.domStorageEnabled = true
                        settings.userAgentString = CHROME_UA
                        webChromeClient = WebChromeClient()
                        webViewClient =
                            object : WebViewClient() {
                                private var triedFallback = false

                                override fun onReceivedError(
                                    view: WebView,
                                    request: android.webkit.WebResourceRequest,
                                    error: android.webkit.WebResourceError,
                                ) {
                                    // The hv3 host differs per environment; if the first
                                    // candidate does not resolve, try the other one once.
                                    if (!triedFallback && url.contains("verify.proton.me")) {
                                        triedFallback = true
                                        view.loadUrl(url.replace("verify.proton.me", "verify.protonmail.ch"))
                                    }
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
