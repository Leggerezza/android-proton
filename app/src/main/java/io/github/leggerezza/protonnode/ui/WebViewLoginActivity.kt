// SPDX-License-Identifier: GPL-3.0-or-later
package io.github.leggerezza.protonnode.ui

import android.app.Activity
import android.content.Intent
import android.os.Bundle
import android.webkit.CookieManager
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
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp

/**
 * Web login: Proton's own page runs in a real WebView, so it carries a browser
 * fingerprint and normally skips the CAPTCHA the API flow hits. As soon as the
 * WebView holds an AUTH-<uid> cookie the activity returns it to the caller.
 */
class WebViewLoginActivity : ComponentActivity() {
    companion object {
        const val EXTRA_UA = "ua"
        const val RESULT_COOKIE = "cookie"
        const val START_URL = "https://account.proton.me/login"
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContent {
            MaterialTheme {
                LoginWebView(intent.getStringExtra(EXTRA_UA).orEmpty()) { cookie ->
                    setResult(
                        Activity.RESULT_OK,
                        Intent().putExtra(RESULT_COOKIE, cookie),
                    )
                    finish()
                }
            }
        }
    }
}

private const val URL = "https://account.proton.me/login"

// Proton serves a broken page to the stock Android WebView UA, so the field and
// the WebView share one desktop Chrome UA.
const val CHROME_UA =
    "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
        "(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

@Composable
private fun LoginWebView(
    ua: String,
    onSession: (String) -> Unit,
) {
    val context = androidx.compose.ui.platform.LocalContext.current
    Column(Modifier.fillMaxSize().padding(8.dp)) {
        Column(Modifier.weight(1f)) {
            androidx.compose.ui.viewinterop.AndroidView(
                modifier = Modifier.fillMaxSize(),
                factory = { ctx ->
                    WebView(ctx).apply {
                        settings.javaScriptEnabled = true
                        settings.domStorageEnabled = true
                        settings.databaseEnabled = true
                        settings.userAgentString = ua.ifEmpty { CHROME_UA }
                        android.webkit.CookieManager
                            .getInstance()
                            .setAcceptThirdPartyCookies(this, true)
                        webChromeClient =
                            object : WebChromeClient() {
                                override fun onConsoleMessage(msg: android.webkit.ConsoleMessage?): Boolean {
                                    android.util.Log.i("WebLogin", msg?.message().orEmpty())
                                    return true
                                }
                            }
                        webViewClient =
                            object : WebViewClient() {
                                override fun onPageFinished(
                                    view: WebView?,
                                    url: String?,
                                ) {
                                    val cookies = CookieManager.getInstance().getCookie(URL) ?: return
                                    if (cookies.contains("AUTH-")) onSession(cookies)
                                }
                            }
                        loadUrl(URL)
                    }
                },
            )
        }
        androidx.compose.material3.Button(
            onClick = {
                val cookies = CookieManager.getInstance().getCookie(URL).orEmpty()
                if (cookies.isNotEmpty()) onSession(cookies)
            },
            modifier = Modifier.fillMaxWidth(),
        ) { Text("我已完成登录") }
        Text(
            "登录成功后会自动返回",
            style = androidx.compose.material3.MaterialTheme.typography.labelSmall,
            modifier = Modifier.padding(8.dp),
        )
    }
}
