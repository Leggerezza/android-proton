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
import io.github.leggerezza.protonnode.BuildConfig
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

        /** Debug only: fires a synthetic success message to exercise the bridge. */
        const val EXTRA_SIMULATE = "simulate"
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

@Composable
private fun Hv3View(
    url: String,
    simulate: Boolean,
    onSolved: (String, String) -> Unit,
) {
    Column(Modifier.fillMaxSize().padding(8.dp)) {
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
                        webChromeClient = WebChromeClient()
                        webViewClient = WebViewClient()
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
                                            "dispatch token=" + token + " type=" + payload.optString("type"),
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
