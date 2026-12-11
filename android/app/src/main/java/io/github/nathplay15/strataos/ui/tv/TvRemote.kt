package io.github.nathplay15.strataos.ui.tv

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
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.wrapContentWidth
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.automirrored.filled.VolumeDown
import androidx.compose.material.icons.automirrored.filled.VolumeOff
import androidx.compose.material.icons.automirrored.filled.VolumeUp
import androidx.compose.material.icons.filled.Home
import androidx.compose.material.icons.filled.KeyboardArrowDown
import androidx.compose.material.icons.filled.KeyboardArrowLeft
import androidx.compose.material.icons.filled.KeyboardArrowRight
import androidx.compose.material.icons.filled.KeyboardArrowUp
import androidx.compose.material.icons.filled.MusicNote
import androidx.compose.material.icons.filled.Pause
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material.icons.filled.SkipNext
import androidx.compose.material.icons.filled.SkipPrevious
import androidx.compose.material.icons.filled.Stop
import androidx.compose.material.icons.filled.Tv
import androidx.compose.material3.FilledTonalIconButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButtonDefaults
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import io.github.nathplay15.strataos.R
import io.github.nathplay15.strataos.net.ApiException
import io.github.nathplay15.strataos.net.TvApp
import io.github.nathplay15.strataos.net.remoteHasVolume
import io.github.nathplay15.strataos.net.tooOld
import io.github.nathplay15.strataos.net.tvApps
import io.github.nathplay15.strataos.net.tvColor
import io.github.nathplay15.strataos.net.tvHome
import io.github.nathplay15.strataos.net.tvKey
import io.github.nathplay15.strataos.net.tvLaunch
import io.github.nathplay15.strataos.net.tvNow
import io.github.nathplay15.strataos.ui.Loaded
import io.github.nathplay15.strataos.ui.adminkit.Empty
import io.github.nathplay15.strataos.ui.adminkit.api
import io.github.nathplay15.strataos.ui.adminkit.rememberData
import io.github.nathplay15.strataos.ui.errorText
import io.github.nathplay15.strataos.ui.toast
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

// The remote of the TV menu (and of the app shown on the TV): what plays,
// the arrows and OK in the lower half of the screen (reached with the thumb),
// back, menu, play/pause, previous/next, stop, the volume (NAS 0.17.2), and
// the apps of the TV home screen. Each key buzzes once.

/** The tile of a TV app: its name on its own colours (no logo is shipped). */
@Composable
fun TvTile(app: TvApp, modifier: Modifier = Modifier, width: Dp = 96.dp, onClick: (() -> Unit)? = null) {
    val bg = Color(tvColor(app.color, 0xFF334155))
    val fg = Color(tvColor(app.text, 0xFFFFFFFF))
    Box(
        modifier.size(width, width * 9 / 16).background(bg, RoundedCornerShape(10.dp)).then(if (onClick != null) Modifier.clickable(onClick = onClick) else Modifier).padding(4.dp),
        contentAlignment = Alignment.Center,
    ) {
        Text(app.name, color = fg, fontWeight = FontWeight.SemiBold, fontSize = if (app.name.length > 12) 11.sp else 13.sp, textAlign = TextAlign.Center, maxLines = 2, overflow = TextOverflow.Ellipsis)
    }
}

@Composable
fun TvRemoteScreen() {
    val ctx = LocalContext.current
    val scope = rememberCoroutineScope()
    val haptic = LocalHapticFeedback.current
    val now = rememberData(Unit, every = 3000) { it.tvNow() }
    val apps = rememberData(Unit) { runCatching { it.tvApps() }.getOrNull() }
    fun send(block: suspend () -> Unit) {
        scope.launch {
            try {
                withContext(Dispatchers.IO) { block() }
            } catch (e: Exception) {
                if (e is kotlinx.coroutines.CancellationException) throw e
                toast(ctx, errorText(ctx, e))
            }
        }
    }
    fun key(k: String) {
        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
        send { api().tvKey(k) }
    }
    val failed = (now.state as? Loaded.Failed)?.error
    if (failed != null && now.value == null) {
        when {
            (failed as? ApiException)?.status == 403 -> { Empty(Icons.Default.Tv, stringResource(R.string.tv_remote_not_allowed)); return }
            failed.tooOld() -> { Empty(Icons.Default.Tv, stringResource(R.string.tv_too_old_remote)); return }
        }
    }
    val n = now.value
    Column(
        Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(16.dp).wrapCenter(),
        verticalArrangement = Arrangement.spacedBy(14.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        // What the TV shows.
        Surface(color = MaterialTheme.colorScheme.surfaceVariant, shape = RoundedCornerShape(16.dp), modifier = Modifier.fillMaxWidth()) {
            Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                when {
                    n == null -> Text(stringResource(R.string.tv_connecting), style = MaterialTheme.typography.bodyMedium)
                    !n.connected -> Text(stringResource(R.string.tv_menu_not_running), style = MaterialTheme.typography.bodyMedium)
                    n.app.isNotEmpty() -> {
                        Text(stringResource(R.string.tv_on_tv, n.app), style = MaterialTheme.typography.titleSmall)
                        OutlinedButton(onClick = { haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove); send { api().tvHome() } }) {
                            Icon(Icons.Default.Home, null, Modifier.size(18.dp))
                            Text(stringResource(R.string.tv_back_to_menu), Modifier.padding(start = 8.dp))
                        }
                    }
                    n.now != null -> {
                        val p = n.now
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Icon(if (p.kind == "music") Icons.Default.MusicNote else Icons.Default.Tv, null, Modifier.size(18.dp))
                            Text(p.title, Modifier.padding(start = 8.dp), style = MaterialTheme.typography.titleSmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        }
                        val sub = listOf(p.artist, p.album).filter { it.isNotEmpty() }.joinToString(" · ")
                        if (sub.isNotEmpty()) Text(sub, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                        if (p.duration > 0) LinearProgressIndicator(progress = { (p.at / p.duration).toFloat().coerceIn(0f, 1f) }, modifier = Modifier.fillMaxWidth())
                    }
                    else -> Text(stringResource(R.string.tv_shows_menu), style = MaterialTheme.typography.bodyMedium)
                }
            }
        }
        // The apps of the TV home screen.
        val row = apps.value?.row.orEmpty().filter { it.missing.isEmpty() }
        if (row.isNotEmpty() && n?.connected == true) {
            LazyRow(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.fillMaxWidth()) {
                items(row, key = { it.id }) { a ->
                    TvTile(a, Modifier.semantics { contentDescription = a.name }) {
                        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                        send { api().tvLaunch(a.id) }
                    }
                }
            }
        }
        Spacer(Modifier.height(8.dp))
        // Back and menu, then the arrows around OK.
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceEvenly) {
            RemoteKey(Icons.AutoMirrored.Filled.ArrowBack, stringResource(R.string.tv_key_back)) { key("back") }
            RemoteKey(Icons.Default.Home, stringResource(R.string.tv_key_menu)) { key("home") }
        }
        Box(Modifier.size(248.dp).background(MaterialTheme.colorScheme.surfaceVariant, CircleShape), contentAlignment = Alignment.Center) {
            Column(horizontalAlignment = Alignment.CenterHorizontally) {
                RemoteKey(Icons.Default.KeyboardArrowUp, stringResource(R.string.tv_key_up), flat = true) { key("up") }
                Row(verticalAlignment = Alignment.CenterVertically) {
                    RemoteKey(Icons.Default.KeyboardArrowLeft, stringResource(R.string.tv_key_left), flat = true) { key("left") }
                    Box(
                        Modifier.padding(6.dp).size(84.dp).background(MaterialTheme.colorScheme.primary, CircleShape).clickable { key("ok") }
                            .semantics { contentDescription = "OK" },
                        contentAlignment = Alignment.Center,
                    ) { Text("OK", color = MaterialTheme.colorScheme.onPrimary, fontWeight = FontWeight.Bold, fontSize = 20.sp) }
                    RemoteKey(Icons.Default.KeyboardArrowRight, stringResource(R.string.tv_key_right), flat = true) { key("right") }
                }
                RemoteKey(Icons.Default.KeyboardArrowDown, stringResource(R.string.tv_key_down), flat = true) { key("down") }
            }
        }
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceEvenly) {
            RemoteKey(Icons.Default.SkipPrevious, stringResource(R.string.tv_key_prev)) { key("prev") }
            RemoteKey(if (n?.now?.paused == false) Icons.Default.Pause else Icons.Default.PlayArrow, stringResource(R.string.tv_key_playpause)) { key("playpause") }
            RemoteKey(Icons.Default.Stop, stringResource(R.string.tv_key_stop)) { key("stop") }
            RemoteKey(Icons.Default.SkipNext, stringResource(R.string.tv_key_next)) { key("next") }
        }
        if (remoteHasVolume(n)) {
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceEvenly) {
                RemoteKey(Icons.AutoMirrored.Filled.VolumeDown, stringResource(R.string.tv_key_volume_down)) { key("volumedown") }
                RemoteKey(Icons.AutoMirrored.Filled.VolumeOff, stringResource(R.string.tv_key_mute)) { key("mute") }
                RemoteKey(Icons.AutoMirrored.Filled.VolumeUp, stringResource(R.string.tv_key_volume_up)) { key("volumeup") }
            }
            if (n?.volume == "player") Text(stringResource(R.string.tv_volume_player), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant, textAlign = TextAlign.Center)
        } else if (n != null) {
            Text(stringResource(R.string.tv_volume_needs_update), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant, textAlign = TextAlign.Center)
        }
    }
}

private fun Modifier.wrapCenter() = this.wrapContentWidth(Alignment.CenterHorizontally).widthIn(max = 520.dp)

/** A key of the remote: 64 dp, with its name read by TalkBack. */
@Composable
private fun RemoteKey(icon: ImageVector, label: String, flat: Boolean = false, onClick: () -> Unit) {
    FilledTonalIconButton(
        onClick = onClick, modifier = Modifier.size(64.dp),
        colors = if (flat) IconButtonDefaults.filledTonalIconButtonColors(containerColor = Color.Transparent) else IconButtonDefaults.filledTonalIconButtonColors(),
    ) { Icon(icon, label, Modifier.size(34.dp)) }
}
