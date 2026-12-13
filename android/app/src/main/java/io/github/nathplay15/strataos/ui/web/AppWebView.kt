package io.github.nathplay15.strataos.ui.web

import android.annotation.SuppressLint
import android.content.ActivityNotFoundException
import android.content.Intent
import android.net.http.SslError
import android.view.ViewGroup
import android.webkit.CookieManager
import android.webkit.SslErrorHandler
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.viewinterop.AndroidView
import io.github.nathplay15.strataos.Graph
import io.github.nathplay15.strataos.R
import io.github.nathplay15.strataos.net.fingerprint
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull

/**
 * An application of the NAS opened inside the app instead of the external
 * browser: on its published HTTPS domain when it has one, else on another
 * port of the NAS host. Same certificate handling as the web interface (the
 * pinned certificate of the NAS is accepted on the NAS host, a public
 * certificate on an app domain, anything else is refused); navigation stays
 * on the app's own origin or the NAS host's app ports, never on the admin
 * origin, and links leaving the NAS open in the browser.
 */

/** The admin interface on the NAS host, on either of its listeners (the
 *  paired port, or the default HTTP/HTTPS ports): an app page must never
 *  load it, whatever scheme it asks with. */
internal fun isAdminOrigin(u: okhttp3.HttpUrl?, base: okhttp3.HttpUrl): Boolean =
    u != null && u.host.equals(base.host, true) && (u.port == base.port || u.port == 7070 || u.port == 7443)

/** Whether an app page may navigate to u inside the WebView: its own origin
 *  (the published domain it was opened on) or an app port of the NAS host,
 *  but never the admin origin itself. */
internal fun appNavigationAllowed(u: okhttp3.HttpUrl?, base: okhttp3.HttpUrl, initial: okhttp3.HttpUrl?): Boolean =
    u != null && !isAdminOrigin(u, base) &&
        (sameOrigin(u, initial ?: base) || ((u.scheme == "http" || u.scheme == "https") && u.host.equals(base.host, true)))

private fun appFrameRequest(request: WebResourceRequest): Boolean {
    val dest = request.requestHeaders["Sec-Fetch-Dest"] ?: request.requestHeaders["sec-fetch-dest"]
    return dest == "iframe" || dest == "frame" || dest == "document" || dest == "object" || dest == "embed"
}
@SuppressLint("SetJavaScriptEnabled")
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun AppWebView(title: String, url: String, onBack: () -> Unit) {
    val ctx = LocalContext.current
    val cfg = Graph.prefs.server
    val base = remember(cfg?.url) { cfg?.url?.trimEnd('/')?.toHttpUrlOrNull() }
    val initial = remember(url) { url.toHttpUrlOrNull() }
    var web by remember { mutableStateOf<WebView?>(null) }
    var progress by remember { mutableIntStateOf(0) }
    // The StrataOS cookies of the NAS host saved before they were expired
    // for an app page (cookies ignore the port: the session cookie must not
    // be sent to an app on another port, where its page could read it).
    // In memory only: if the process dies while an app is shown, the web
    // interface simply signs in again through its one-time code.
    var savedCookies by remember { mutableStateOf<Map<String, String>>(emptyMap()) }

    // System back goes back in the pages first; the arrow leaves.
    val pageBack: () -> Unit = { val w = web; if (w != null && w.canGoBack()) w.goBack() else onBack() }
    androidx.activity.compose.BackHandler(onBack = pageBack)
    DisposableEffect(Unit) {
        onDispose {
            web?.destroy()
            // Put the StrataOS cookies back, one by one with the attributes
            // the NAS set them with (Path=/, HttpOnly, SameSite=Strict, and
            // Secure on HTTPS). A sensitive cookie the app planted itself
            // (fixation) is expired instead of kept.
            if (cfg != null && base != null) restoreNasCookies(base, savedCookies)
            savedCookies = emptyMap()
        }
    }

    Scaffold(contentWindowInsets = WindowInsets(0, 0, 0, 0), topBar = {
        TopAppBar(
            title = { Text(title, maxLines = 1) },
            navigationIcon = { IconButton(onClick = pageBack) { Icon(Icons.AutoMirrored.Filled.ArrowBack, stringResource(R.string.back)) } },
            actions = { IconButton(onClick = { web?.reload() }) { Icon(Icons.Default.Refresh, stringResource(R.string.refresh)) } },
        )
    }) { pad ->
        Box(Modifier.padding(pad).fillMaxSize()) {
            if (cfg != null && base != null) {
                AndroidView(modifier = Modifier.fillMaxSize(), factory = { c ->
                    WebView(c).apply {
                        layoutParams = ViewGroup.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT)
                        val cm = CookieManager.getInstance()
                        cm.setAcceptCookie(true)
                        cm.setAcceptThirdPartyCookies(this, false)
                        // Expire the StrataOS session and device cookies for
                        // the NAS host while an app page is shown. Omitting
                        // them from a setCookie string would not remove them
                        // from the jar; each one is expired explicitly.
                        savedCookies = stripNasCookies(base)
                        settings.javaScriptEnabled = true
                        settings.domStorageEnabled = true
                        settings.allowFileAccess = false
                        settings.allowContentAccess = false
                        settings.mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
                        settings.setSupportMultipleWindows(false)
                        settings.userAgentString = settings.userAgentString + " StrataOS-Android"
                        webViewClient = object : WebViewClient() {
                            override fun onReceivedSslError(view: WebView, handler: SslErrorHandler, err: SslError) {
                                val presented = err.certificate?.let { x509Of(it) }?.let { fingerprint(it) }
                                val host = err.url?.toHttpUrlOrNull()?.host
                                if (sslOverride(presented, cfg.fingerprint, cfg.caOnly, host, base.host)) handler.proceed() else handler.cancel()
                            }

                            override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
                                val u = request.url.toString().toHttpUrlOrNull()
                                // The app's own origin (its published domain) and the
                                // NAS host's app ports stay in the app; the admin
                                // origin and anything else open in the browser.
                                if (appNavigationAllowed(u, base, initial)) return false
                                try { c.startActivity(Intent(Intent.ACTION_VIEW, request.url).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) } catch (_: ActivityNotFoundException) {}
                                return true
                            }

                            override fun shouldInterceptRequest(view: WebView, request: WebResourceRequest): WebResourceResponse? {
                                if (request.isForMainFrame) return null
                                val u = request.url.toString().toHttpUrlOrNull()
                                // Nothing of the admin origin loads inside an app
                                // page, and frames stay on the app's own origin
                                // or the NAS host's app ports. Plain sub-resources
                                // (CDN scripts, images) stay allowed; mixed
                                // content is already refused above.
                                if (isAdminOrigin(u, base) || (appFrameRequest(request) && !appNavigationAllowed(u, base, initial))) {
                                    return WebResourceResponse("text/plain", "utf-8", java.io.ByteArrayInputStream(ByteArray(0)))
                                }
                                return null
                            }
                        }
                        webChromeClient = object : WebChromeClient() {
                            override fun onProgressChanged(view: WebView, p: Int) { progress = p }
                        }
                        web = this
                        loadUrl(url)
                    }
                })
                if (progress in 1..99) LinearProgressIndicator(progress = { progress / 100f }, Modifier.fillMaxWidth().align(Alignment.TopCenter))
            }
        }
    }
}

/** The StrataOS cookies an app page must never receive, with the Max-Age the NAS sets them with. */
private val NAS_COOKIES = listOf("strata_session" to 12 * 3600, "strata_device" to 400 * 24 * 3600)

/** Parses a Cookie header value into name/value pairs. */
internal fun parseCookies(header: String?): Map<String, String> =
    header?.split(";")?.mapNotNull {
        val part = it.trim()
        val i = part.indexOf('=')
        if (i <= 0) null else part.substring(0, i) to part.substring(i + 1)
    }?.toMap() ?: emptyMap()

/** The URLs a cookie of this host is set/expired through (cookies ignore the port). */
private fun cookieUrls(base: okhttp3.HttpUrl): List<String> {
    val host = if (base.host.contains(':')) "[${base.host}]" else base.host
    return listOf(base.toString(), "https://$host/")
}

private fun cookieAttrs(base: okhttp3.HttpUrl, maxAge: Int): String =
    "; Path=/; Max-Age=$maxAge; HttpOnly; SameSite=Strict" + if (base.scheme == "https") "; Secure" else ""

/** Saves then expires the StrataOS cookies of the NAS host; returns the saved values. */
private fun stripNasCookies(base: okhttp3.HttpUrl): Map<String, String> {
    val cm = CookieManager.getInstance()
    val saved = parseCookies(cm.getCookie(base.toString())).filterKeys { k -> NAS_COOKIES.any { it.first == k } }
    for ((name, _) in NAS_COOKIES) {
        for (url in cookieUrls(base)) cm.setCookie(url, "$name=" + cookieAttrs(base, 0))
    }
    cm.flush()
    return saved
}

/** Restores the saved StrataOS cookies, expiring any the app planted itself. */
private fun restoreNasCookies(base: okhttp3.HttpUrl, saved: Map<String, String>) {
    val cm = CookieManager.getInstance()
    for ((name, maxAge) in NAS_COOKIES) {
        val value = saved[name]
        for (url in cookieUrls(base)) {
            cm.setCookie(url, "$name=${value ?: ""}" + cookieAttrs(base, if (value == null) 0 else maxAge))
        }
    }
    cm.flush()
}
