package io.github.nathplay15.strataos.ui.control

import android.content.ClipData
import android.content.Intent
import android.net.Uri
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.size
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.runtime.toMutableStateList
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalClipboard
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.toClipEntry
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import io.github.nathplay15.strataos.R
import io.github.nathplay15.strataos.net.manage.a
import io.github.nathplay15.strataos.net.manage.b
import io.github.nathplay15.strataos.net.manage.json
import io.github.nathplay15.strataos.net.manage.l
import io.github.nathplay15.strataos.net.manage.o
import io.github.nathplay15.strataos.net.manage.s
import io.github.nathplay15.strataos.net.manage.sendObj
import io.github.nathplay15.strataos.ui.Loaded
import io.github.nathplay15.strataos.ui.adminkit.AreaScreen
import io.github.nathplay15.strataos.ui.adminkit.Choice
import io.github.nathplay15.strataos.ui.adminkit.Field
import io.github.nathplay15.strataos.ui.adminkit.Refreshable
import io.github.nathplay15.strataos.ui.adminkit.ScrollColumn
import io.github.nathplay15.strataos.ui.adminkit.SectionCard
import io.github.nathplay15.strataos.ui.adminkit.SwitchLine
import io.github.nathplay15.strataos.ui.adminkit.rememberActions
import io.github.nathplay15.strataos.ui.adminkit.rememberData
import io.github.nathplay15.strataos.ui.api
import io.github.nathplay15.strataos.ui.errorText
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put

// The AI providers of the assistant (0.15.6): several at once (a local
// Ollama, an API key, a ChatGPT account), one the default. The same routes
// as the web: GET/PUT /api/assistant/providers (secrets masked), the model
// list POST /api/assistant/providers/models, and the ChatGPT sign-in by code.

/** One provider as edited; [raw] keeps what the app does not show. */
internal data class ProviderEdit(
    val raw: JsonObject, val id: String, val name: String, val kind: String, val url: String, val key: String,
    val model: String, val think: Boolean, val light: String, val email: String,
) {
    fun json(): JsonObject = JsonObject(raw + mapOf(
        "id" to JsonPrimitive(id), "name" to JsonPrimitive(name), "kind" to JsonPrimitive(kind), "url" to JsonPrimitive(url),
        "key" to JsonPrimitive(key), "model" to JsonPrimitive(model), "think" to JsonPrimitive(think), "light" to JsonPrimitive(light),
    ))

    companion object {
        fun of(o: JsonObject) = ProviderEdit(o, o.s("id"), o.s("name"), o.s("kind").ifEmpty { "endpoint" }, o.s("url"), o.s("key"),
            o.s("model"), o.b("think"), o.s("light"), o.s("chatgptEmail"))

        fun new(name: String, kind: String, url: String = "") = ProviderEdit(JsonObject(emptyMap()),
            (1..12).map { "0123456789abcdef".random() }.joinToString(""), name, kind, url, "", "", false, "", "")
    }
}

private const val OLLAMA = "http://127.0.0.1:11434/v1"

@Composable
fun AssistantSettingsScreen(onBack: () -> Unit) {
    val data = rememberData(Unit) { it.json("/api/assistant/providers").o() }
    val actions = rememberActions()
    val r = LocalResources.current
    AreaScreen(stringResource(R.string.set_assistant), onBack) { pad ->
        Refreshable(data, pad) { s ->
            val list = remember(s) { s["providers"].a().map { ProviderEdit.of(it.o()) }.toMutableStateList() }
            var def by remember(s) { mutableStateOf(s.s("default")) }
            ScrollColumn {
                if (list.isEmpty()) Hint(stringResource(R.string.ai_none))
                list.forEachIndexed { i, p ->
                    ProviderCard(p, def == p.id, saved = s["providers"].a().map { it.o() }.firstOrNull { it.s("id") == p.id },
                        onDefault = { def = p.id }, onChange = { list[i] = it }, onRemove = {
                            list.removeAt(i)
                            if (def == p.id) def = list.firstOrNull()?.id ?: ""
                        }, onConnected = data.reload)
                }
                SectionCard(stringResource(R.string.ai_add)) {
                    fun add(p: ProviderEdit) { list.add(p); if (def.isEmpty()) def = p.id }
                    OutlinedButton(onClick = { add(ProviderEdit.new(r.getString(R.string.ai_local), "endpoint", OLLAMA)) }, Modifier.fillMaxWidth()) { Text(stringResource(R.string.ai_add_local)) }
                    OutlinedButton(onClick = { add(ProviderEdit.new("ChatGPT", "chatgpt")) }, Modifier.fillMaxWidth()) { Text(stringResource(R.string.ai_add_chatgpt)) }
                    OutlinedButton(onClick = { add(ProviderEdit.new("OpenAI", "endpoint", "https://api.openai.com/v1")) }, Modifier.fillMaxWidth()) { Text(stringResource(R.string.ai_add_key)) }
                }
                Hint(stringResource(R.string.set_assistant_help))
                Button(enabled = !actions.busy, onClick = {
                    actions.run(done = r.getString(R.string.b_saved), after = data.reload) { a ->
                        a.sendObj("PUT", "/api/assistant/providers", buildJsonObject {
                            put("providers", JsonArray(list.map { it.json() }))
                            put("default", def)
                        })
                    }
                }, modifier = Modifier.fillMaxWidth()) { Text(stringResource(R.string.b_save)) }
            }
        }
    }
}

@Composable
private fun ProviderCard(p: ProviderEdit, isDefault: Boolean, saved: JsonObject?, onDefault: () -> Unit, onChange: (ProviderEdit) -> Unit, onRemove: () -> Unit, onConnected: () -> Unit) {
    val r = LocalResources.current
    SectionCard(p.name.ifEmpty { p.kind }) {
        Field(stringResource(R.string.ai_name), p.name, { onChange(p.copy(name = it.take(40))) })
        if (p.kind == "endpoint") {
            Field(stringResource(R.string.set_endpoint), p.url, { onChange(p.copy(url = it.trim())) }, help = stringResource(R.string.set_endpoint_help))
            Field(stringResource(R.string.set_api_key), p.key, { onChange(p.copy(key = it)) }, secret = true, help = stringResource(R.string.set_api_key_help))
        } else {
            Hint(stringResource(R.string.ai_chatgpt_experimental))
            val email = saved?.s("chatgptEmail").orEmpty()
            if (email.isNotEmpty()) {
                Text(stringResource(R.string.ai_connected_as, email), style = MaterialTheme.typography.bodyMedium)
                val actions = rememberActions()
                OutlinedButton(enabled = !actions.busy, onClick = {
                    actions.run(after = onConnected) { a -> a.sendObj("POST", "/api/assistant/chatgpt/disconnect", buildJsonObject { put("provider", p.id) }) }
                }) { Text(stringResource(R.string.ai_disconnect)) }
            } else {
                ChatGPTSignIn(p.id, onConnected)
            }
        }
        ModelField(p, saved, onChange)
        if (p.kind == "endpoint") {
            Choice(stringResource(R.string.set_light), listOf("" to r.getString(R.string.set_auto), "on" to r.getString(R.string.usr_on), "off" to r.getString(R.string.usr_off)), p.light, { onChange(p.copy(light = it)) })
            SwitchLine(stringResource(R.string.set_think), p.think, sub = stringResource(R.string.set_think_help)) { onChange(p.copy(think = it)) }
        }
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            if (isDefault) Text(stringResource(R.string.ai_default), color = MaterialTheme.colorScheme.primary, fontWeight = FontWeight.SemiBold)
            else TextButton(onClick = onDefault) { Text(stringResource(R.string.ai_make_default)) }
            TextButton(onClick = onRemove) { Text(stringResource(R.string.a_delete)) }
        }
    }
}

/** The model: chosen in the list the NAS reads from the provider, or typed. */
@Composable
private fun ModelField(p: ProviderEdit, saved: JsonObject?, onChange: (ProviderEdit) -> Unit) {
    val ctx = LocalContext.current
    val r = LocalResources.current
    val connected = p.kind == "chatgpt" && saved?.s("chatgptEmail").orEmpty().isNotEmpty()
    val body = when {
        p.kind == "chatgpt" && connected -> buildJsonObject { put("id", p.id); put("kind", "chatgpt") }
        p.kind == "endpoint" && (p.url.startsWith("http://") || p.url.startsWith("https://")) ->
            buildJsonObject { put("id", p.id); put("kind", "endpoint"); put("url", p.url); put("key", p.key) }
        else -> null
    }
    var state by remember { mutableStateOf<Loaded<List<Pair<String, String>>>?>(null) }
    LaunchedEffect(body.toString()) {
        if (body == null) { state = null; return@LaunchedEffect }
        delay(600)
        state = Loaded.Loading
        state = try {
            val o = withContext(Dispatchers.IO) { api().sendObj("POST", "/api/assistant/providers/models", body).o() }
            Loaded.Ok(o["models"].a().map { it.o() }.map { m -> m.s("id") to m.s("name").ifEmpty { m.s("id") } })
        } catch (e: Exception) {
            if (e is kotlinx.coroutines.CancellationException) throw e
            Loaded.Failed(e)
        }
    }
    var custom by remember(p.id) { mutableStateOf(false) }
    val models = (state as? Loaded.Ok)?.value
    // A provider without a model takes the first of its list.
    LaunchedEffect(models, p.model) { if (p.model.isEmpty() && !models.isNullOrEmpty()) onChange(p.copy(model = models.first().first)) }
    if (models != null && models.isNotEmpty() && !custom && (p.model.isEmpty() || models.any { it.first == p.model })) {
        val options = models + ("\u0000" to r.getString(R.string.ai_custom_model))
        Choice(stringResource(R.string.set_model), options, p.model.ifEmpty { models.first().first }, {
            if (it == "\u0000") custom = true else onChange(p.copy(model = it))
        })
    } else {
        Field(stringResource(R.string.set_model), p.model, { onChange(p.copy(model = it.trim())) },
            help = when (val st = state) {
                is Loaded.Failed -> errorText(ctx, st.error)
                Loaded.Loading -> r.getString(R.string.ai_loading_models)
                else -> "mistral-small-latest, qwen3:4b, gpt-5.5…"
            })
        if (custom && !models.isNullOrEmpty()) TextButton(onClick = { custom = false }) { Text(stringResource(R.string.ai_model_list)) }
    }
}

/**
 * ChatGPT sign-in for one provider: first a one-time code typed on OpenAI's
 * page (the NAS waits for the approval), else, step by step, the sign-in in
 * a browser and the address it ends on pasted back.
 */
@Composable
private fun ChatGPTSignIn(provider: String, onConnected: () -> Unit) {
    val ctx = LocalContext.current
    val r = LocalResources.current
    val scope = rememberCoroutineScope()
    val clipboard = LocalClipboard.current
    val actions = rememberActions()
    var device by remember { mutableStateOf<JsonObject?>(null) }
    var error by remember { mutableStateOf("") }
    var manual by remember { mutableStateOf(false) }
    var pasted by remember { mutableStateOf("") }
    Text(stringResource(R.string.ai_connect_chatgpt), fontWeight = FontWeight.SemiBold)
    val d = device
    if (d == null) {
        Hint(stringResource(R.string.ai_code_help))
        Button(enabled = !actions.busy, onClick = {
            error = ""
            actions.run { a -> device = a.sendObj("POST", "/api/assistant/chatgpt/device/start", buildJsonObject { put("provider", provider) }).o() }
        }) { Text(stringResource(R.string.ai_code_start)) }
    } else {
        val link = d.s("verification")
        Text(stringResource(R.string.ai_code_step1), style = MaterialTheme.typography.bodyMedium)
        OutlinedButton(onClick = { runCatching { ctx.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(link))) } }) { Text(link.removePrefix("https://")) }
        Text(stringResource(R.string.ai_code_step2), style = MaterialTheme.typography.bodyMedium)
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(d.s("userCode"), fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.headlineSmall, fontWeight = FontWeight.Bold)
            TextButton(onClick = { scope.launch { clipboard.setClipEntry(ClipData.newPlainText("code", d.s("userCode")).toClipEntry()) } }) { Text(stringResource(R.string.ai_copy)) }
        }
        Text(stringResource(R.string.ai_code_step3), style = MaterialTheme.typography.bodyMedium)
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp)
            Text(stringResource(R.string.ai_waiting), style = MaterialTheme.typography.bodySmall)
            TextButton(onClick = { device = null }) { Text(stringResource(R.string.cancel)) }
        }
        Hint(stringResource(R.string.ai_code_warning))
        // Polls the NAS, which asks OpenAI, at the interval OpenAI gave.
        LaunchedEffect(d) {
            val every = d.l("interval").coerceIn(2, 30) * 1000
            val until = System.currentTimeMillis() + d.l("expiresIn") * 1000
            while (device == d) {
                delay(every)
                if (System.currentTimeMillis() > until) { device = null; error = r.getString(R.string.ai_code_expired); break }
                try {
                    val res = withContext(Dispatchers.IO) { api().sendObj("POST", "/api/assistant/chatgpt/device/poll", buildJsonObject { put("id", d.s("id")) }).o() }
                    if (res.b("done")) { device = null; onConnected(); break }
                } catch (e: Exception) {
                    if (e is kotlinx.coroutines.CancellationException) throw e
                    device = null
                    error = errorText(ctx, e)
                    break
                }
            }
        }
    }
    if (error.isNotEmpty()) Text(error, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall)
    TextButton(onClick = { manual = !manual }) { Text(stringResource(if (manual) R.string.ai_manual_hide else R.string.ai_manual_show)) }
    if (manual) {
        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Text(stringResource(R.string.ai_manual_1), style = MaterialTheme.typography.bodyMedium)
            OutlinedButton(enabled = !actions.busy, onClick = {
                actions.run { a ->
                    val u = a.sendObj("POST", "/api/assistant/chatgpt/start", buildJsonObject { put("provider", provider) }).o().s("url")
                    withContext(Dispatchers.Main) { runCatching { ctx.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(u))) } }
                }
            }) { Text(stringResource(R.string.ai_manual_open)) }
            Text(stringResource(R.string.ai_manual_2), style = MaterialTheme.typography.bodyMedium)
            Text(stringResource(R.string.ai_manual_3), style = MaterialTheme.typography.bodyMedium)
            val problem = callbackProblem(pasted)
            Field(stringResource(R.string.ai_paste), pasted, { pasted = it }, error = problem?.let { r.getString(it) }, help = r.getString(R.string.ai_paste_help))
            Button(enabled = !actions.busy && pasted.isNotBlank() && problem == null, onClick = {
                actions.run(done = r.getString(R.string.ai_connected), after = onConnected) { a ->
                    a.sendObj("POST", "/api/assistant/chatgpt/finish", buildJsonObject { put("url", pasted.trim()) })
                }
            }) { Text(stringResource(R.string.ai_manual_finish)) }
        }
    }
}

/** What is wrong with a pasted callback address (a string resource), or null. */
internal fun callbackProblem(text: String): Int? {
    val t = text.trim()
    if (t.isEmpty()) return null
    val u = runCatching { java.net.URI(t) }.getOrNull()
    if (u == null || u.host.isNullOrEmpty()) return R.string.ai_paste_not_address
    val q = u.rawQuery.orEmpty().split("&").associate { it.substringBefore("=") to it.substringAfter("=", "") }
    if (q["error"].orEmpty().isNotEmpty()) return R.string.ai_paste_refused
    if (q["code"].orEmpty().isEmpty() || q["state"].orEmpty().isEmpty()) return R.string.ai_paste_no_code
    return null
}
