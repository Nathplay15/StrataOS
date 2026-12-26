package io.github.nathplay15.strataos.ui.photos

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Favorite
import androidx.compose.material.icons.filled.FavoriteBorder
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import io.github.nathplay15.strataos.Graph
import io.github.nathplay15.strataos.R
import io.github.nathplay15.strataos.net.Api
import io.github.nathplay15.strataos.net.favoriteTarget
import io.github.nathplay15.strataos.net.favorites
import io.github.nathplay15.strataos.net.setFavorites
import io.github.nathplay15.strataos.ui.errorText
import io.github.nathplay15.strataos.ui.toast
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/**
 * The account's favourite photos and videos (NAS 0.24+), for the hearts of
 * Photos and Videos. [supported] stays false on an older NAS (404) or while
 * the list could not be read: the hearts are hidden then, with no error.
 * [changes] counts the changes made here, so a Favourites view can reload.
 */
class FavoriteState {
    var supported by mutableStateOf(false)
        private set
    var paths by mutableStateOf<Set<String>>(emptySet())
        private set
    var changes by mutableIntStateOf(0)
        private set

    operator fun contains(path: String) = path in paths

    /** Reads the list from the NAS (blocking: call it off the main thread). */
    fun load(api: Api) {
        val now = try {
            api.favorites()
        } catch (e: Exception) {
            if (supported) throw e // a network error later on: keep what we have
            null
        }
        supported = now != null
        paths = now.orEmpty()
    }

    /** Adds or removes [selection] (blocking); returns whether they were added. */
    fun toggle(api: Api, selection: Collection<String>): Boolean {
        val on = favoriteTarget(selection, paths)
        paths = api.setFavorites(selection, on)
        changes++
        return on
    }
}

/** The favourites of the account, read once when shown. */
@Composable
fun rememberFavorites(): FavoriteState {
    val s = remember { FavoriteState() }
    LaunchedEffect(s) {
        withContext(Dispatchers.IO) {
            val a = Graph.api() ?: return@withContext
            s.load(a) // never throws before the first list: an error just hides the hearts
        }
    }
    return s
}

/** Toggles favourites with a toast when it worked (several) or did not. */
@Composable
fun rememberFavoriteToggle(fav: FavoriteState, after: () -> Unit = {}): (Collection<String>) -> Unit {
    val ctx = LocalContext.current
    val res = LocalResources.current
    val scope = rememberCoroutineScope()
    return { sel ->
        if (sel.isNotEmpty()) scope.launch {
            runCatching { withContext(Dispatchers.IO) { fav.toggle(Graph.api() ?: error("signed out"), sel) } }
                .onSuccess { on ->
                    if (sel.size > 1) toast(ctx, res.getQuantityString(if (on) R.plurals.ph_fav_added else R.plurals.ph_fav_removed, sel.size, sel.size))
                    after()
                }
                .onFailure { toast(ctx, errorText(ctx, it)) }
        }
    }
}

/** The heart button of a selection or of one item: filled when all of them are favourites. */
@Composable
fun HeartButton(fav: FavoriteState, selection: Collection<String>, onClick: () -> Unit, tint: Color? = null) {
    if (!fav.supported || selection.isEmpty()) return
    val on = !favoriteTarget(selection, fav.paths)
    IconButton(onClick = onClick) {
        val label = stringResource(if (on) R.string.a_unfavorite else R.string.a_add_favorite)
        val icon = if (on) Icons.Default.Favorite else Icons.Default.FavoriteBorder
        if (tint != null) Icon(icon, label, tint = tint) else Icon(icon, label)
    }
}

/** The small filled heart on the thumbnail of a favourite. */
@Composable
fun HeartBadge(modifier: Modifier = Modifier) {
    // On a dark disc, readable on light pictures and posters.
    Icon(Icons.Default.Favorite, stringResource(R.string.a_favorite), modifier.background(Color(0x66000000), CircleShape).padding(3.dp).size(16.dp), tint = Color.White)
}
