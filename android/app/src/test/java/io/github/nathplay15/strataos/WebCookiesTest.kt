package io.github.nathplay15.strataos

import io.github.nathplay15.strataos.ui.web.parseCookies
import org.junit.Assert.assertEquals
import org.junit.Test

class WebCookiesTest {
    @Test fun parse() {
        assertEquals(
            mapOf("strata_session" to "abc", "strata_device" to "xyz", "app" to "1"),
            parseCookies("strata_session=abc; strata_device=xyz; app=1"),
        )
        assertEquals(mapOf("a" to "b=c"), parseCookies("a=b=c"))
        assertEquals(emptyMap<String, String>(), parseCookies(null))
        assertEquals(emptyMap<String, String>(), parseCookies(""))
        assertEquals(emptyMap<String, String>(), parseCookies("noequals; =orphan"))
    }
}
