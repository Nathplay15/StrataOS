package io.github.nathplay15.strataos.ui.apps

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.Checkbox
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.ListItem
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.github.nathplay15.strataos.R
import io.github.nathplay15.strataos.net.CatalogSource
import io.github.nathplay15.strataos.net.CommunityApp
import io.github.nathplay15.strataos.net.CommunityCheck
import io.github.nathplay15.strataos.net.CommunityInstalled
import io.github.nathplay15.strataos.net.InvalidApp
import io.github.nathplay15.strataos.net.RejectGroup
import io.github.nathplay15.strataos.net.Risk
import io.github.nathplay15.strataos.net.SourcePreview
import io.github.nathplay15.strataos.net.acceptStore
import io.github.nathplay15.strataos.net.addStore
import io.github.nathplay15.strataos.net.approvalOf
import io.github.nathplay15.strataos.net.community
import io.github.nathplay15.strataos.net.communityCheck
import io.github.nathplay15.strataos.net.communityInstall
import io.github.nathplay15.strataos.net.communityLists
import io.github.nathplay15.strataos.net.communityStackCheck
import io.github.nathplay15.strataos.net.communityStackUpdate
import io.github.nathplay15.strataos.net.communityStores
import io.github.nathplay15.strataos.net.covered
import io.github.nathplay15.strataos.net.initialValues
import io.github.nathplay15.strataos.net.manage.NasJob
import io.github.nathplay15.strataos.net.refreshStore
import io.github.nathplay15.strataos.net.removeStore
import io.github.nathplay15.strataos.net.risks
import io.github.nathplay15.strataos.net.suggestedStores
import io.github.nathplay15.strataos.ui.Chip
import io.github.nathplay15.strataos.ui.Load
import io.github.nathplay15.strataos.ui.Refreshable
import io.github.nathplay15.strataos.ui.Tone
import io.github.nathplay15.strataos.ui.color
import io.github.nathplay15.strataos.ui.adminkit.JobDialog
import io.github.nathplay15.strataos.ui.api
import io.github.nathplay15.strataos.ui.errorText
import io.github.nathplay15.strataos.ui.rememberActions
import io.github.nathplay15.strataos.ui.rememberLoad
import io.github.nathplay15.strataos.ui.storage.FullDialog
import io.github.nathplay15.strataos.ui.toast
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

// Other stores of the NAS Store: CasaOS, ZimaOS, Portainer stores and
// StrataOS catalogs, maintained by third parties and not verified by
// StrataOS. A store is added after a preview (its apps, those it cannot
// install and why), pinned to that exact version; each app is installed
// after the permissions it needs on the NAS are approved one by one.

/** Runs a NAS call off the main thread; errors as a toast. */
@Composable
private fun rememberRunner(): (suspend () -> Unit) -> Unit {
    val scope = rememberCoroutineScope()
    val ctx = LocalContext.current
    val res = LocalResources.current
    return { block ->
        scope.launch {
            try {
                withContext(Dispatchers.IO) { block() }
            } catch (e: Exception) {
                if (e is kotlinx.coroutines.CancellationException) throw e
                toast(ctx, errorText(ctx, e))
            }
        }
    }
}

@Composable
fun StoresTab() {
    val load = rememberLoad(Unit) { api().community() }
    var q by rememberSaveable { mutableStateOf("") }
    var manage by remember { mutableStateOf(false) }
    var install by remember { mutableStateOf<CommunityApp?>(null) }
    var openInst by remember { mutableStateOf<CommunityInstalled?>(null) }
    Refreshable(load) { d ->
        val (installed, apps) = communityLists(d, q)
        LazyColumn(Modifier.fillMaxSize()) {
            item {
                Column(Modifier.padding(12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(stringResource(R.string.st_intro), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    OutlinedButton(onClick = { manage = true }) { Text(stringResource(R.string.st_manage)) }
                    if (d.sources.any { it.pending.isNotEmpty() }) Text(stringResource(R.string.st_pending_any), style = MaterialTheme.typography.bodySmall, color = Tone.WARN.color())
                    if (d.sources.isNotEmpty()) OutlinedTextField(q, { q = it }, placeholder = { Text(stringResource(R.string.a_search_apps)) }, singleLine = true, modifier = Modifier.fillMaxWidth())
                }
            }
            if (d.sources.isEmpty()) item {
                Box(Modifier.fillMaxWidth().padding(24.dp), contentAlignment = Alignment.Center) {
                    Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(12.dp)) {
                        Text(stringResource(R.string.st_none), style = MaterialTheme.typography.bodyLarge)
                        Text(stringResource(R.string.st_none_help), style = MaterialTheme.typography.bodySmall)
                        Button(onClick = { manage = true }) { Text(stringResource(R.string.st_add_store)) }
                    }
                }
            }
            items(installed, key = { "i" + it.stack }) { i ->
                ListItem(
                    headlineContent = { Text(i.name + " " + i.version) },
                    supportingContent = { Text(if (i.orphaned) stringResource(R.string.st_orphaned) else stringResource(R.string.st_from, i.sourceName, i.stack), maxLines = 2) },
                    leadingContent = { Letter(i.name) },
                    trailingContent = { if (i.update) Chip(stringResource(R.string.a_update_available), Tone.WARN) else Chip(stringResource(R.string.a_installed), Tone.OK) },
                    modifier = Modifier.clickable { openInst = i },
                )
                HorizontalDivider()
            }
            items(apps, key = { "a" + it.source + "/" + it.id }) { a ->
                ListItem(
                    headlineContent = { Text(a.name) },
                    overlineContent = { Text(stringResource(R.string.st_by, a.sourceName, a.maintainer), maxLines = 1, overflow = TextOverflow.Ellipsis) },
                    supportingContent = { Text(a.description, maxLines = 2, overflow = TextOverflow.Ellipsis) },
                    leadingContent = { Letter(a.name) },
                    modifier = Modifier.clickable { install = a },
                )
                HorizontalDivider()
            }
            if (d.sources.isNotEmpty() && installed.isEmpty() && apps.isEmpty()) item { Text(stringResource(R.string.a_no_results), Modifier.padding(24.dp)) }
        }
    }
    if (manage) StoresDialog(onClose = { manage = false; load.reload() })
    install?.let { a -> InstallDialog(a, onClose = { install = null }) { install = null; load.reload() } }
    openInst?.let { i -> InstalledDialog(i, onClose = { openInst = null }) { openInst = null; load.reload() } }
}

@Composable
private fun Letter(name: String) {
    Box(Modifier.size(40.dp).background(MaterialTheme.colorScheme.tertiaryContainer, RoundedCornerShape(10.dp)), contentAlignment = Alignment.Center) {
        Text(name.take(1).uppercase(), color = MaterialTheme.colorScheme.onTertiaryContainer, style = MaterialTheme.typography.titleMedium)
    }
}

/** "Community · not verified by StrataOS". */
@Composable
private fun CommunityChip() = Chip(stringResource(R.string.st_not_verified), Tone.WARN)

/** The apps a store cannot install, grouped by reason. */
@Composable
private fun Rejected(invalid: List<InvalidApp>, groups: List<RejectGroup>) {
    if (invalid.isEmpty()) return
    var open by remember { mutableStateOf(false) }
    TextButton(onClick = { open = !open }) { Text(stringResource(R.string.st_rejected, invalid.size)) }
    if (open) {
        if (groups.isNotEmpty()) groups.forEach { g -> Text("${g.count} · ${g.reason.ifEmpty { stringResource(R.string.st_other_reasons) }}", style = MaterialTheme.typography.bodySmall) }
        else invalid.take(30).forEach { Text("${it.id}: ${it.error}", style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace) }
    }
}

/** The stores: refresh, accept a change, remove; add one (preview, then add). */
@Composable
private fun StoresDialog(onClose: () -> Unit) {
    val ctx = LocalContext.current
    val res = LocalResources.current
    val run = rememberRunner()
    var tick by remember { mutableIntStateOf(0) }
    val list: Load<List<CatalogSource>> = rememberLoad(tick) { api().communityStores() }
    var url by remember { mutableStateOf("") }
    var key by remember { mutableStateOf("") }
    var showKey by remember { mutableStateOf(false) }
    var preview by remember { mutableStateOf<SourcePreview?>(null) }
    var busy by remember { mutableStateOf(false) }
    fun go(block: suspend () -> Unit) { busy = true; run { try { block() } finally { busy = false } } }
    FullDialog(stringResource(R.string.st_stores), onClose) {
        Card(colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.errorContainer.copy(alpha = 0.35f))) {
            Text(stringResource(R.string.st_warning), Modifier.padding(12.dp), style = MaterialTheme.typography.bodySmall)
        }
        val sources = list.value.orEmpty()
        if (list.value != null && sources.isEmpty()) Text(stringResource(R.string.st_none), style = MaterialTheme.typography.bodyMedium)
        sources.forEach { s ->
            Card(Modifier.fillMaxWidth()) {
                Column(Modifier.padding(12.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        Text(s.name, Modifier.weight(1f), style = MaterialTheme.typography.titleSmall)
                        Chip(stringResource(if (s.trust == "signed") R.string.st_signed else R.string.st_pinned), if (s.trust == "signed") Tone.OK else Tone.NEUTRAL)
                    }
                    Text(stringResource(R.string.st_apps_n, s.apps), style = MaterialTheme.typography.bodySmall)
                    Text(s.url, style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    if (s.lastError.isNotEmpty()) Text(s.lastError, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
                    Rejected(s.invalid, s.rejected)
                    if (s.pending.isNotEmpty()) {
                        Text(stringResource(R.string.st_pending, s.pending.take(16) + "…"), style = MaterialTheme.typography.bodySmall)
                        Button(enabled = !busy, onClick = { go { api().acceptStore(s.id, s.pending); toast(ctx, res.getString(R.string.st_accepted)); tick++ } }) { Text(stringResource(R.string.st_accept)) }
                    }
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        OutlinedButton(enabled = !busy, onClick = { go { api().refreshStore(s.id); toast(ctx, res.getString(R.string.st_refreshed)); tick++ } }) { Text(stringResource(R.string.st_refresh)) }
                        TextButton(enabled = !busy, onClick = { go { api().removeStore(s.id); toast(ctx, res.getString(R.string.st_removed)); tick++ } }) { Text(stringResource(R.string.st_remove), color = MaterialTheme.colorScheme.error) }
                    }
                }
            }
        }
        HorizontalDivider()
        Text(stringResource(R.string.st_add_store), style = MaterialTheme.typography.titleMedium)
        OutlinedTextField(url, { url = it; preview = null }, label = { Text(stringResource(R.string.st_address)) }, singleLine = true, modifier = Modifier.fillMaxWidth(),
            supportingText = { Text(stringResource(R.string.st_address_help)) })
        Text(stringResource(R.string.st_known), style = MaterialTheme.typography.bodySmall)
        Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            suggestedStores.forEach { x -> FilterChip(url == x.url, { url = x.url; key = ""; preview = null }, { Text(x.name) }) }
        }
        TextButton(onClick = { showKey = !showKey }) { Text(stringResource(R.string.st_key_optional)) }
        if (showKey) OutlinedTextField(key, { key = it; preview = null }, label = { Text(stringResource(R.string.st_key)) }, singleLine = true, modifier = Modifier.fillMaxWidth(),
            supportingText = { Text(stringResource(R.string.st_key_help)) })
        val p = preview
        if (p == null) {
            Button(enabled = !busy && url.isNotBlank(), onClick = {
                go {
                    val r = api().addStore(url, key, "")
                    if (r.confirm != null) preview = r.confirm else { url = ""; key = ""; tick++; toast(ctx, res.getString(R.string.st_added)) }
                }
            }) { Text(stringResource(R.string.st_preview)) }
        } else {
            Card(Modifier.fillMaxWidth()) {
                Column(Modifier.padding(12.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text(stringResource(R.string.st_preview_line, p.name, p.apps), style = MaterialTheme.typography.titleSmall)
                    if (p.maintainer.isNotEmpty()) Text(stringResource(R.string.st_maintained, p.maintainer), style = MaterialTheme.typography.bodySmall)
                    Rejected(p.invalid, p.rejected)
                    Text(stringResource(R.string.st_pin_note), style = MaterialTheme.typography.bodySmall)
                    Text("sha256 " + p.sha256, style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace)
                    if (p.signed) Text(stringResource(R.string.st_signed_note), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Button(enabled = !busy, onClick = { go { api().addStore(url, key, p.sha256); preview = null; url = ""; key = ""; tick++; toast(ctx, res.getString(R.string.st_added)) } }) { Text(stringResource(R.string.st_add_this)) }
                        TextButton(onClick = { preview = null }) { Text(stringResource(R.string.cancel)) }
                    }
                }
            }
        }
    }
}

/** What the app gets on the NAS, and a checkbox per risky grant. */
@Composable
private fun Permissions(c: CommunityCheck, ticked: Set<Risk>, onTick: (Risk, Boolean) -> Unit) {
    val g = c.grants
    if (g.images.isNotEmpty()) Text(stringResource(R.string.st_images, g.images.joinToString(", ")), style = MaterialTheme.typography.bodySmall)
    if (g.ports.isNotEmpty()) Text(stringResource(R.string.st_ports, g.ports.joinToString(", ") { (it.published.ifEmpty { "?" }) + " → " + it.service + ":" + it.target + "/" + it.protocol }), style = MaterialTheme.typography.bodySmall)
    if (g.folders.isNotEmpty()) Text(stringResource(R.string.st_folders, g.folders.joinToString(", ") { it.source + " → " + it.service + ":" + it.target }), style = MaterialTheme.typography.bodySmall)
    if (g.ports.isEmpty() && g.folders.isEmpty() && g.hostPaths.isEmpty()) Text(stringResource(R.string.st_no_port_folder), style = MaterialTheme.typography.bodySmall)
    if (g.dockerSocket) Text(stringResource(R.string.st_docker_socket), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
    risks(c).forEach { r ->
        val text = when (r.kind) {
            "privileged" -> stringResource(R.string.st_risk_privileged, r.value)
            "hostPath" -> stringResource(R.string.st_risk_path, r.value)
            "hostNetwork" -> stringResource(R.string.st_risk_network, r.value)
            "hostNamespaces" -> stringResource(R.string.st_risk_namespaces, r.value)
            "device" -> stringResource(R.string.st_risk_device, r.value)
            "capability" -> stringResource(R.string.st_risk_capability, r.value)
            else -> stringResource(R.string.st_risk_security, r.value)
        } + if (r.new) " · " + stringResource(R.string.st_new) else ""
        val color = if (r.danger) MaterialTheme.colorScheme.error else Color(0xFFB7791F)
        Card(colors = CardDefaults.cardColors(containerColor = color.copy(alpha = 0.10f)), modifier = Modifier.fillMaxWidth()) {
            Row(Modifier.padding(8.dp), verticalAlignment = Alignment.CenterVertically) {
                Checkbox(r in ticked, { onTick(r, it) })
                Text(text, color = color, style = MaterialTheme.typography.bodyMedium)
            }
        }
    }
}

/** Install a community app: its settings, then what it gets on the NAS, approved. */
@Composable
private fun InstallDialog(a: CommunityApp, onClose: () -> Unit, done: () -> Unit) {
    val run = rememberRunner()
    var name by remember { mutableStateOf(a.id.lowercase()) }
    var values by remember { mutableStateOf(initialValues(a)) }
    var check by remember { mutableStateOf<CommunityCheck?>(null) }
    var ticked by remember { mutableStateOf(setOf<Risk>()) }
    var job by remember { mutableStateOf<NasJob?>(null) }
    var busy by remember { mutableStateOf(false) }
    val valid = Regex("^[a-z0-9][a-z0-9_-]{0,62}$").matches(name)
    FullDialog(stringResource(R.string.st_install_title, a.name), onClose) {
        Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) { CommunityChip(); Chip(a.sourceName); Chip(a.version) }
        if (a.description.isNotEmpty()) Text(a.description)
        Text(stringResource(R.string.st_maintained, a.maintainer), style = MaterialTheme.typography.bodySmall)
        val c = check
        if (c == null) {
            OutlinedTextField(name, { name = it.trim().lowercase() }, label = { Text(stringResource(R.string.a_stack_name)) }, singleLine = true, modifier = Modifier.fillMaxWidth())
            a.vars.forEach { v ->
                OutlinedTextField(values[v.key] ?: "", { values = values + (v.key to it) }, label = { Text(v.label.ifEmpty { v.key }) }, singleLine = true, modifier = Modifier.fillMaxWidth(),
                    visualTransformation = if (v.type == "password") PasswordVisualTransformation() else VisualTransformation.None,
                    supportingText = if (v.type == "path") ({ Text(stringResource(R.string.st_path_help)) }) else null)
            }
            Button(enabled = valid && !busy, onClick = { busy = true; run { try { check = api().communityCheck(a, name, values); ticked = emptySet() } finally { busy = false } } }, modifier = Modifier.fillMaxWidth()) {
                Text(stringResource(R.string.st_review))
            }
        } else {
            Text(stringResource(R.string.st_what_gets), style = MaterialTheme.typography.titleSmall)
            Permissions(c, ticked) { r, on -> ticked = if (on) ticked + r else ticked - r }
            val ok = covered(c.required, approvalOf(ticked))
            if (!ok) Text(stringResource(R.string.st_tick_all), style = MaterialTheme.typography.bodySmall)
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                TextButton(onClick = { check = null }) { Text(stringResource(R.string.st_back)) }
                Button(enabled = ok && !busy, colors = if (c.required.privileged) ButtonDefaults.buttonColors(containerColor = MaterialTheme.colorScheme.error) else ButtonDefaults.buttonColors(),
                    onClick = { busy = true; run { try { job = api().communityInstall(a, name, values, approvalOf(ticked)) } finally { busy = false } } }) { Text(stringResource(R.string.a_install)) }
            }
        }
    }
    job?.let { j -> JobDialog(j) { ok -> job = null; if (ok != false) done() } }
}

/** An installed community app: open, update (permissions approved again), uninstall. */
@Composable
private fun InstalledDialog(i: CommunityInstalled, onClose: () -> Unit, changed: () -> Unit) {
    val ctx = LocalContext.current
    val res = LocalResources.current
    val run = rememberRunner()
    val act = rememberActions()
    var check by remember { mutableStateOf<CommunityCheck?>(null) }
    var ticked by remember { mutableStateOf(setOf<Risk>()) }
    var job by remember { mutableStateOf<NasJob?>(null) }
    var uninstalling by remember { mutableStateOf(false) }
    var web by remember { mutableStateOf<String?>(null) }
    web?.let { url -> io.github.nathplay15.strataos.ui.web.AppWebView(i.name, url) { web = null }; return }
    FullDialog(i.name, onClose) {
        Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) { CommunityChip(); if (i.status.isNotEmpty()) Chip(i.status) }
        Text(if (i.orphaned) stringResource(R.string.st_orphaned) else stringResource(R.string.st_from, i.sourceName, i.stack), style = MaterialTheme.typography.bodySmall)
        appUrl(i.port, i.exposure)?.let { url -> Button(onClick = { web = url }, modifier = Modifier.fillMaxWidth()) { Text(stringResource(R.string.a_open_in_app)) } }
        val c = check
        if (i.update && c == null) OutlinedButton(onClick = { run { check = api().communityStackCheck(i.stack); ticked = emptySet() } }, modifier = Modifier.fillMaxWidth()) {
            Text(stringResource(R.string.st_update_to, i.latest))
        }
        if (c != null) {
            Text(stringResource(R.string.st_update_from, c.from, c.version), style = MaterialTheme.typography.bodySmall)
            Permissions(c, ticked) { r, on -> ticked = if (on) ticked + r else ticked - r }
            Button(enabled = covered(c.required, approvalOf(ticked)), onClick = { run { job = api().communityStackUpdate(i.stack, approvalOf(ticked)) } }) { Text(stringResource(R.string.a_update_now)) }
        }
        Button(onClick = { uninstalling = true }, colors = ButtonDefaults.buttonColors(containerColor = MaterialTheme.colorScheme.error), modifier = Modifier.fillMaxWidth()) {
            Text(stringResource(R.string.a_uninstall))
        }
    }
    if (uninstalling) UninstallDialog(i.stack, i.name, act, onDismiss = { uninstalling = false }) { onClose(); changed() }
    job?.let { j -> JobDialog(j) { ok -> job = null; if (ok != false) { toast(ctx, res.getString(R.string.a_job_done)); changed() } } }
}
