package io.github.nathplay15.strataos.manage

import io.github.nathplay15.strataos.R
import io.github.nathplay15.strataos.net.AssistantConfig
import io.github.nathplay15.strataos.net.AssistantModels
import io.github.nathplay15.strataos.net.json
import io.github.nathplay15.strataos.ui.control.ProviderEdit
import io.github.nathplay15.strataos.ui.control.callbackProblem
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class AssistantProvidersTest {
    @Test
    fun pastedCallbackIsChecked() {
        assertNull(callbackProblem(""))
        assertEquals(R.string.ai_paste_not_address, callbackProblem("not an address"))
        assertEquals(R.string.ai_paste_no_code, callbackProblem("http://localhost:1455/auth/callback"))
        assertEquals(R.string.ai_paste_refused, callbackProblem("http://localhost:1455/auth/callback?error=access_denied"))
        assertNull(callbackProblem(" http://localhost:1455/auth/callback?code=c1&state=s1 "))
    }

    @Test
    fun providersRoundTrip() {
        val o = json.parseToJsonElement("""{"id":"p1","name":"Cloud","kind":"endpoint","url":"https://api.example.com/v1","key":"********","model":"m","light":"on","extra":1}""").jsonObject
        val p = ProviderEdit.of(o)
        val back = p.copy(model = "m2").json()
        assertEquals("********", back["key"].toString().trim('"'))
        assertEquals("m2", back["model"].toString().trim('"'))
        assertEquals("1", back["extra"].toString()) // fields the app does not know are kept
    }

    @Test
    fun configAndModelsParse() {
        val c = json.decodeFromString(AssistantConfig.serializer(), """{"enabled":true,"model":"m","default":"a","providers":[{"id":"a","name":"Local","kind":"endpoint","model":"m","ready":true,"default":true}]}""")
        assertEquals("Local", c.providers.single().name)
        val m = json.decodeFromString(AssistantModels.serializer(), """{"models":[{"id":"gpt-5.5","name":"GPT-5.5"}],"listed":true}""")
        assertEquals("gpt-5.5", m.models.single().id)
    }
}
