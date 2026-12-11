package io.github.nathplay15.strataos.ui.tv

import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.rememberScrollState
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.ArrowDownward
import androidx.compose.material.icons.filled.ArrowUpward
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.CheckCircle
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material.icons.filled.Error
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material.icons.filled.Tv
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.Checkbox
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import io.github.nathplay15.strataos.Graph
import io.github.nathplay15.strataos.R
import io.github.nathplay15.strataos.net.TvApp
import io.github.nathplay15.strataos.net.TvAppsAdmin
import io.github.nathplay15.strataos.net.TvRowEntry
import io.github.nathplay15.strataos.net.WaydroidCheck
import io.github.nathplay15.strataos.net.checkTvApps
import io.github.nathplay15.strataos.net.checkWidevine
import io.github.nathplay15.strataos.net.entries
import io.github.nathplay15.strataos.net.hdmiSettings
import io.github.nathplay15.strataos.net.installComponent
import io.github.nathplay15.strataos.net.installWidevine
import io.github.nathplay15.strataos.net.manage.NasJob
import io.github.nathplay15.strataos.net.moved
import io.github.nathplay15.strataos.net.users
import io.github.nathplay15.strataos.net.noteKeys
import io.github.nathplay15.strataos.net.removeWidevine
import io.github.nathplay15.strataos.net.saveHdmi
import io.github.nathplay15.strataos.net.saveTvRow
import io.github.nathplay15.strataos.net.setTvAndroid
import io.github.nathplay15.strataos.net.setTvAutoUpdate
import io.github.nathplay15.strataos.net.tooOld
import io.github.nathplay15.strataos.net.tvAppsAdmin
import io.github.nathplay15.strataos.net.tvFilters
import io.github.nathplay15.strataos.net.tvLaunch
import io.github.nathplay15.strataos.net.tvSections
import io.github.nathplay15.strataos.ui.LocalOpenWeb
import io.github.nathplay15.strataos.ui.Loaded
import io.github.nathplay15.strataos.ui.SectionScaffold
import io.github.nathplay15.strataos.ui.adminkit.Choice
import io.github.nathplay15.strataos.ui.adminkit.Confirm
import io.github.nathplay15.strataos.ui.adminkit.Empty
import io.github.nathplay15.strataos.ui.adminkit.Field
import io.github.nathplay15.strataos.ui.adminkit.JobDialog
import io.github.nathplay15.strataos.ui.adminkit.Refreshable
import io.github.nathplay15.strataos.ui.adminkit.ScrollColumn
import io.github.nathplay15.strataos.ui.adminkit.SectionCard
import io.github.nathplay15.strataos.ui.adminkit.StatusBadge
import io.github.nathplay15.strataos.ui.adminkit.SwitchLine
import io.github.nathplay15.strataos.ui.adminkit.Tone
import io.github.nathplay15.strataos.ui.adminkit.rememberActions
import io.github.nathplay15.strataos.ui.adminkit.rememberData
import io.github.nathplay15.strataos.ui.adminkit.readable
import io.github.nathplay15.strataos.ui.formatDate

/**
 * The TV plugged into the NAS: the remote (every account an administrator
 * allowed), and for administrators the apps of the TV home screen and the
 * TV menu's settings (NAS 0.16; apps 0.17).
 */
@Composable
fun TvArea(back: () -> Unit) {
    val admin = Graph.prefs.server?.isAdmin == true
    var tab by rememberSaveable { mutableIntStateOf(0) }
    val tabs = if (admin) listOf(R.string.tv_tab_remote, R.string.tv_tab_apps, R.string.tv_tab_settings).map { stringResource(it) } else emptyList()
    SectionScaffold(stringResource(R.string.tv_title), back, tabs = tabs, tab = tab, onTab = { tab = it }) { m ->
        Box(m) {
            when (if (admin) tab else 0) {
                0 -> TvRemoteScreen()
                1 -> TvAppsScreen()
                else -> TvSettingsScreen()
            }
        }
    }
}

/** The badges of an app: on this NAS, protected video, not installed… */
@OptIn(androidx.compose.foundation.layout.ExperimentalLayoutApi::class)
@Composable
private fun AppBadges(a: TvApp, widevine: Boolean) {
    FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
        if (a.local) StatusBadge(stringResource(R.string.tv_on_this_nas), Tone.Ok)
        if (a.drm) {
            if (widevine) StatusBadge(stringResource(R.string.tv_drm_720p), Tone.Neutral) else StatusBadge(stringResource(R.string.tv_drm_needed), Tone.Warn)
        }
        if (a.missing == "install") StatusBadge(stringResource(R.string.tv_not_installed), Tone.Warn)
        if (a.missing == "server") StatusBadge(stringResource(R.string.tv_needs_address), Tone.Warn)
    }
}

/** The honest notes of an app, in plain words. */
@Composable
fun appNotes(a: TvApp): List<String> {
    val countries = a.countries.take(6).joinToString(", ") { cc -> runCatching { java.util.Locale.Builder().setRegion(cc).build().displayCountry }.getOrNull()?.ifEmpty { null } ?: cc } + if (a.countries.size > 6) "…" else ""
    return a.noteKeys().map {
        when (it) {
            "removed" -> stringResource(R.string.tv_note_removed)
            "linux" -> stringResource(R.string.tv_note_linux)
            "geo" -> stringResource(R.string.tv_note_geo, countries)
            else -> stringResource(R.string.tv_note_gamepad)
        }
    }
}

@Composable
private fun groupLabel(g: String): String = when (g) {
    "films" -> stringResource(R.string.tv_group_films)
    "channels" -> stringResource(R.string.tv_group_channels)
    "video" -> stringResource(R.string.tv_group_video)
    "music" -> stringResource(R.string.tv_group_music)
    "sport" -> stringResource(R.string.tv_group_sport)
    "games" -> stringResource(R.string.tv_group_games)
    "servers" -> stringResource(R.string.tv_group_servers)
    "native" -> stringResource(R.string.tv_group_native)
    "android" -> "Android"
    "other" -> stringResource(R.string.tv_group_other)
    "all" -> stringResource(R.string.tv_all)
    else -> g
}

/** Administrators: the apps of the TV home screen and what they need. */
@Composable
private fun TvAppsScreen() {
    val res = LocalResources.current
    val data = rememberData(Unit) { it.tvAppsAdmin() }
    val users = rememberData(Unit) { runCatching { it.users() }.getOrDefault(emptyList()) }
    val actions = rememberActions()
    var job by remember { mutableStateOf<NasJob?>(null) }
    var adding by remember { mutableStateOf(false) }
    var removeWv by remember { mutableStateOf(false) }
    val failed = (data.state as? Loaded.Failed)?.error
    if (failed != null && failed.tooOld()) { Empty(Icons.Default.Tv, stringResource(R.string.tv_too_old_apps)); return }
    Refreshable(data, PaddingValues(0.dp)) { d ->
        var edit by remember(d) { mutableStateOf(d.entries()) }
        var open by remember(d) { mutableStateOf<String?>(null) }
        val dirty = edit != d.entries()
        val all = d.catalog + d.row.filter { r -> d.catalog.none { it.id == r.id } }
        fun app(id: String) = all.firstOrNull { it.id == id }
        val accounts = users.value.orEmpty()
        LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            item {
                SectionCard(stringResource(R.string.tv_home_row)) {
                    Text(stringResource(R.string.tv_home_row_help), style = MaterialTheme.typography.bodySmall)
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        OutlinedButton(onClick = { adding = true }) { Icon(Icons.Default.Add, null, Modifier.size(18.dp)); Text(stringResource(R.string.tv_add_apps), Modifier.padding(start = 6.dp)) }
                        Button(enabled = dirty && !actions.busy, onClick = { actions.run(done = res.getString(R.string.b_saved), after = data.reload) { it.saveTvRow(edit) } }) { Text(stringResource(R.string.b_save)) }
                        if (dirty) TextButton(onClick = { edit = d.entries() }) { Text(stringResource(R.string.tv_undo)) }
                    }
                    if (dirty) Text(stringResource(R.string.tv_not_saved), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.primary)
                }
            }
            if (edit.isEmpty()) item { Text(stringResource(R.string.tv_row_empty), Modifier.padding(8.dp), color = MaterialTheme.colorScheme.onSurfaceVariant) }
            itemsIndexed(edit, key = { _, e -> e.id }) { i, e ->
                val a = app(e.id) ?: return@itemsIndexed
                RowCard(a, e, i, edit.size, d.widevine.installed, accounts.map { it.username }, expanded = open == e.id, canLaunch = !dirty,
                    onExpand = { open = if (open == e.id) null else e.id },
                    onMove = { by -> edit = edit.moved(i, by) },
                    onRemove = { edit = edit.filterIndexed { k, _ -> k != i } },
                    onSet = { ne -> edit = edit.mapIndexed { k, x -> if (k == i) ne else x } },
                    onLaunch = { actions.run(done = res.getString(R.string.tv_opening)) { it.tvLaunch(a.id) } })
            }
            // Programs the row needs.
            val wanted = edit.mapNotNull { app(it.id) }.filter { it.kind == "native" && it.missing == "install" }.map { it.component }.distinct()
            items(wanted) { c ->
                InstallRow(stringResource(if (c == "kodi") R.string.tv_install_kodi else R.string.tv_install_retroarch)) { actions.run { job = it.installComponent(c) } }
            }
            if (!d.xdotool) item { InstallRow(stringResource(R.string.tv_install_tv_tools)) { actions.run { job = it.installComponent("tv") } } }
            d.updates?.let { u ->
                item {
                    SectionCard(stringResource(R.string.tv_app_list)) {
                        SwitchLine(stringResource(R.string.tv_auto_update), u.auto, enabled = !actions.busy, sub = stringResource(R.string.tv_auto_update_help)) { on ->
                            actions.run(after = data.reload) { it.setTvAutoUpdate(on) }
                        }
                        Text(if (u.source == "downloaded") stringResource(R.string.tv_list_downloaded, u.apps, formatDate(u.updated)) else stringResource(R.string.tv_list_builtin, u.apps), style = MaterialTheme.typography.bodySmall)
                        if (u.error.isNotEmpty()) Text(u.error, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
                        OutlinedButton(enabled = !actions.busy, onClick = {
                            actions.run(after = data.reload) { api ->
                                val r = api.checkTvApps()
                                actions.say(when {
                                    r.error.isNotEmpty() -> r.error
                                    r.updated -> res.getQuantityString(R.plurals.tv_list_updated, r.added, r.added)
                                    else -> res.getString(R.string.tv_list_up_to_date, r.apps)
                                })
                            }
                        }) { Text(stringResource(R.string.tv_check_apps)) }
                    }
                }
            }
            item {
                val wv = d.widevine
                SectionCard(stringResource(R.string.tv_widevine)) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        if (wv.installed) StatusBadge(stringResource(R.string.tv_widevine_on, wv.version), Tone.Ok) else StatusBadge(stringResource(R.string.tv_off), Tone.Neutral)
                    }
                    Text(stringResource(R.string.tv_widevine_help), style = MaterialTheme.typography.bodySmall)
                    if (wv.method.isEmpty()) Text(stringResource(R.string.tv_widevine_none, d.arch), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
                    if (wv.method.isNotEmpty() && !wv.installed) Button(enabled = !actions.busy, onClick = { actions.run { job = it.installWidevine() } }) { Text(stringResource(R.string.tv_widevine_turn_on)) }
                    if (wv.installed) Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        if (wv.method == "google") OutlinedButton(enabled = !actions.busy, onClick = { actions.run(after = data.reload) { it.checkWidevine() } }) { Text(stringResource(R.string.tv_check_now)) }
                        TextButton(onClick = { removeWv = true }) { Text(stringResource(R.string.tv_remove), color = MaterialTheme.colorScheme.error) }
                    }
                    d.updates?.widevine?.let { c -> if (wv.installed && c.checked.isNotEmpty()) Text(stringResource(R.string.tv_last_check, formatDate(c.checked)), style = MaterialTheme.typography.bodySmall) }
                }
            }
            item {
                SectionCard(stringResource(R.string.tv_android)) {
                    SwitchLine(stringResource(R.string.tv_android), d.android.enabled, enabled = !actions.busy, sub = stringResource(R.string.tv_android_help)) { on ->
                        actions.run(after = data.reload) { it.setTvAndroid(on) }
                    }
                    if (d.android.enabled) {
                        d.android.checks.forEach { c -> CheckLine(c) }
                        if (d.android.refusal.isNotEmpty()) Text(d.android.refusal, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
                        if (d.android.hardware && !d.android.ready) InstallRow(stringResource(R.string.tv_install_android)) { actions.run { job = it.installComponent("android") } }
                    }
                }
            }
        }
        if (adding) AddAppsDialog(all, edit, d.widevine.installed, d.android.enabled, onClose = { adding = false },
            onAdd = { id -> edit = edit + TvRowEntry(id) }, onRemove = { id -> edit = edit.filter { it.id != id } })
        if (removeWv) Confirm(stringResource(R.string.tv_widevine_remove_title), stringResource(R.string.tv_widevine_remove_text), stringResource(R.string.tv_remove),
            onConfirm = { actions.run(after = data.reload) { it.removeWidevine() } }, onDismiss = { removeWv = false })
    }
    job?.let { j -> JobDialog(j) { job = null; data.reload() } }
}

@Composable
private fun CheckLine(c: WaydroidCheck) {
    val label = when (c.id) {
        "arch" -> stringResource(R.string.tv_check_arch, c.detail)
        "memory" -> stringResource(R.string.tv_check_memory, c.detail)
        "binder" -> stringResource(R.string.tv_check_binder)
        "waydroid" -> stringResource(R.string.tv_check_waydroid)
        "compositor" -> stringResource(R.string.tv_check_compositor)
        "image" -> stringResource(R.string.tv_check_image)
        "gpu" -> stringResource(R.string.tv_check_gpu)
        else -> c.id
    }
    Row(verticalAlignment = Alignment.CenterVertically) {
        Icon(if (c.ok) Icons.Default.CheckCircle else Icons.Default.Error, null, Modifier.size(18.dp),
            tint = if (c.ok) androidx.compose.ui.graphics.Color(0xFF1E9E5A) else if (c.id == "gpu") MaterialTheme.colorScheme.onSurfaceVariant else MaterialTheme.colorScheme.error)
        Text(label, Modifier.padding(start = 8.dp), style = MaterialTheme.typography.bodySmall)
    }
}

@Composable
private fun InstallRow(text: String, onInstall: () -> Unit) {
    Card(Modifier.fillMaxWidth()) {
        Row(Modifier.padding(12.dp), verticalAlignment = Alignment.CenterVertically) {
            Text(text, Modifier.weight(1f), style = MaterialTheme.typography.bodySmall)
            OutlinedButton(onClick = onInstall) { Text(stringResource(R.string.tv_install)) }
        }
    }
}

/** An app of the row: move up/down, remove, open on the TV; tapped, the accounts it shows for and its server address. */
@OptIn(androidx.compose.foundation.layout.ExperimentalLayoutApi::class)
@Composable
private fun RowCard(
    a: TvApp, e: TvRowEntry, i: Int, count: Int, widevine: Boolean, accounts: List<String>, expanded: Boolean, canLaunch: Boolean,
    onExpand: () -> Unit, onMove: (Int) -> Unit, onRemove: () -> Unit, onSet: (TvRowEntry) -> Unit, onLaunch: () -> Unit,
) {
    Card(Modifier.fillMaxWidth().readable()) {
        Column(Modifier.padding(12.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                TvTile(a, width = 80.dp, onClick = onExpand)
                Column(Modifier.weight(1f).padding(start = 10.dp)) {
                    Text(a.name, style = MaterialTheme.typography.titleSmall)
                    if (e.hidden.isNotEmpty()) Text(stringResource(R.string.tv_hidden_for, e.hidden.joinToString(", ")), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                IconButton(onClick = { onMove(-1) }, enabled = i > 0) { Icon(Icons.Default.ArrowUpward, stringResource(R.string.tv_move_up)) }
                IconButton(onClick = { onMove(1) }, enabled = i < count - 1) { Icon(Icons.Default.ArrowDownward, stringResource(R.string.tv_move_down)) }
                IconButton(onClick = onRemove) { Icon(Icons.Default.Delete, stringResource(R.string.tv_remove_from_row)) }
            }
            AppBadges(a, widevine)
            appNotes(a).forEach { Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant) }
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                if (canLaunch && a.missing.isEmpty()) TextButton(onClick = onLaunch) { Icon(Icons.Default.PlayArrow, null, Modifier.size(18.dp)); Text(stringResource(R.string.tv_open_on_tv), Modifier.padding(start = 4.dp)) }
                TextButton(onClick = onExpand) { Text(stringResource(if (expanded) R.string.tv_less else R.string.tv_who_sees_it)) }
            }
            if (expanded) {
                if (a.kind == "server" && !a.local) Field(stringResource(R.string.tv_server_address), e.server, { onSet(e.copy(server = it.trim())) },
                    help = stringResource(if (a.id == "plex") R.string.tv_server_plex else R.string.tv_server_help))
                if (accounts.size > 1) {
                    Text(stringResource(R.string.tv_shown_for), style = MaterialTheme.typography.labelLarge)
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        accounts.forEach { u ->
                            val on = u !in e.hidden
                            FilterChip(on, { onSet(e.copy(hidden = if (on) e.hidden + u else e.hidden - u)) }, { Text(u) },
                                leadingIcon = if (on) ({ Icon(Icons.Default.Check, null, Modifier.size(16.dp)) }) else null)
                        }
                    }
                    Text(stringResource(R.string.tv_shown_for_help), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }
        }
    }
}

/** The TV catalog: search, sections (the NAS's country first, then other countries), add or take off. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun AddAppsDialog(all: List<TvApp>, row: List<TvRowEntry>, widevine: Boolean, android: Boolean, onClose: () -> Unit, onAdd: (String) -> Unit, onRemove: (String) -> Unit) {
    var query by rememberSaveable { mutableStateOf("") }
    var filter by rememberSaveable { mutableStateOf("all") }
    val sections = tvSections(all, query, filter, android)
    val inRow = row.map { it.id }.toSet()
    Dialog(onDismissRequest = onClose, properties = DialogProperties(usePlatformDefaultWidth = false)) {
        Scaffold(contentWindowInsets = WindowInsets(0, 0, 0, 0), topBar = {
            TopAppBar(title = { Text(stringResource(R.string.tv_add_apps)) }, navigationIcon = { IconButton(onClick = onClose) { Icon(Icons.Default.Close, stringResource(R.string.tv_done)) } },
                actions = { TextButton(onClick = onClose) { Text(stringResource(R.string.tv_done)) } })
        }) { pad ->
            LazyColumn(Modifier.padding(pad).fillMaxSize(), contentPadding = PaddingValues(12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                item {
                    OutlinedTextField(query, { query = it }, placeholder = { Text(stringResource(R.string.tv_search)) }, singleLine = true, modifier = Modifier.fillMaxWidth())
                    Row(Modifier.horizontalScroll(rememberScrollState()).padding(top = 6.dp), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        tvFilters(all, android).forEach { f -> FilterChip(filter == f, { filter = f }, { Text(groupLabel(f)) }) }
                    }
                    Text(stringResource(R.string.tv_add_help), Modifier.padding(top = 4.dp), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                if (sections.isEmpty()) item { Text(stringResource(R.string.tv_no_match), Modifier.padding(16.dp)) }
                sections.forEach { s ->
                    item(key = "h" + s.key) { Text(groupLabel(s.key), Modifier.padding(top = 10.dp), style = MaterialTheme.typography.titleMedium) }
                    items(s.apps, key = { s.key + it.id }) { a ->
                        Row(Modifier.fillMaxWidth().padding(vertical = 4.dp), verticalAlignment = Alignment.Top) {
                            TvTile(a, width = 72.dp)
                            Column(Modifier.weight(1f).padding(horizontal = 10.dp), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                                Text(a.name, style = MaterialTheme.typography.titleSmall)
                                AppBadges(a, widevine)
                                appNotes(a).forEach { Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant) }
                            }
                            if (a.id in inRow) TextButton(onClick = { onRemove(a.id) }) { Icon(Icons.Default.Check, null, Modifier.size(18.dp)); Text(stringResource(R.string.tv_added)) }
                            else OutlinedButton(onClick = { onAdd(a.id) }, enabled = row.size < 40) { Text(stringResource(R.string.tv_add)) }
                        }
                        HorizontalDivider()
                    }
                }
            }
        }
    }
}

/** Administrators: the TV menu on or off, the account whose library it shows, who may use the remote. */
@OptIn(androidx.compose.foundation.layout.ExperimentalLayoutApi::class)
@Composable
private fun TvSettingsScreen() {
    val res = LocalResources.current
    val web = LocalOpenWeb.current
    val data = rememberData(Unit) { it.hdmiSettings() }
    val users = rememberData(Unit) { runCatching { it.users() }.getOrDefault(emptyList()) }
    val actions = rememberActions()
    Refreshable(data, PaddingValues(0.dp)) { h ->
        var on by remember(h) { mutableStateOf(h.enabled) }
        var account by remember(h) { mutableStateOf(h.account) }
        var remote by remember(h) { mutableStateOf(h.remote) }
        val list = users.value.orEmpty()
        ScrollColumn {
            SectionCard(stringResource(R.string.tv_menu)) {
                SwitchLine(stringResource(R.string.tv_menu_on), on, sub = stringResource(R.string.tv_menu_on_help)) { on = it }
                Text(h.display?.let { stringResource(R.string.tv_detected, it.connector, it.mode) } ?: stringResource(R.string.tv_not_detected), style = MaterialTheme.typography.bodySmall)
                if (!h.browser) Text(stringResource(R.string.tv_no_browser), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
            }
            SectionCard(stringResource(R.string.tv_library)) {
                Choice(stringResource(R.string.tv_library), listOf("" to stringResource(R.string.tv_none)) + list.map { it.username to it.username }, account, { account = it })
                Text(stringResource(R.string.tv_library_help), style = MaterialTheme.typography.bodySmall)
                if (list.any { it.username == account && it.role == "admin" }) Text(stringResource(R.string.tv_library_admin), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
            }
            SectionCard(stringResource(R.string.tv_remote_accounts)) {
                Text(stringResource(R.string.tv_remote_accounts_help), style = MaterialTheme.typography.bodySmall)
                list.forEach { u ->
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Checkbox(u.username in remote, { c -> remote = if (c) remote + u.username else remote - u.username })
                        Text(u.username)
                    }
                }
            }
            Button(enabled = !actions.busy, onClick = { actions.run(done = res.getString(R.string.b_saved), after = data.reload) { it.saveHdmi(on, account, remote) } }) { Text(stringResource(R.string.b_save)) }
            OutlinedButton(onClick = { web("/system/settings#settings-hdmi", res.getString(R.string.tv_title)) }) { Text(stringResource(R.string.tv_more_settings)) }
            Text(stringResource(R.string.tv_more_settings_help), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
    }
}
