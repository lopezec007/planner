package io.github.lopezec007.planner.data.api

import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.After
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.RecordedRequest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Before
import org.junit.Test

class PlannerApiTest {
    private lateinit var server: MockWebServer
    private lateinit var api: PlannerApi

    @Before
    fun setUp() {
        server = MockWebServer()
        server.start()
        api = PlannerApi(PlannerApi.parseBaseUrl(server.url("/").toString())!!)
    }

    @After
    fun tearDown() = server.shutdown()

    @Test
    fun parsesLooseAddresses() {
        assertEquals("http://10.8.0.1:8080/", PlannerApi.parseBaseUrl("10.8.0.1:8080").toString())
        assertEquals("http://planner.lan:8080/", PlannerApi.parseBaseUrl(" planner.lan:8080/ ").toString())
        assertEquals("https://x.example/", PlannerApi.parseBaseUrl("https://x.example").toString())
        assertNull(PlannerApi.parseBaseUrl(""))
        assertNull(PlannerApi.parseBaseUrl("ftp://x"))
    }

    @Test
    fun listsItemsAndTolerantOfUnknownFields() = runBlocking {
        server.enqueue(
            MockResponse().setHeader("Content-Type", "application/json").setBody(
                """[{"id":3,"type":"task","key":"T-1","num":1,"parent_id":1,"title":"Clean","description":"",
                     "owner_id":1,"assignee_id":null,"status":"todo","start_date":"2026-10-20","start_firm":false,
                     "end_date":null,"end_firm":false,"urgency":7,"importance":8,"blocked":false,"color":"",
                     "sort_order":1,"created_at":"x","updated_at":"y","closed_at":null,"blocked_by":[],"blocks":[4],
                     "attachments":[{"id":9,"item_id":3,"name":"a.pdf","content_type":"application/pdf","size":12,"created_at":"z"}],
                     "something_new":true}]""",
            ),
        )
        val items = api.listItems()
        assertEquals(1, items.size)
        assertEquals("T-1", items[0].key)
        assertEquals(listOf(4L), items[0].blocks)
        assertEquals("a.pdf", items[0].attachments.single().name)
        assertEquals("/api/items", server.takeRequest().path)
    }

    @Test
    fun patchSendsNullToClearAndSurfacesErrors() = runBlocking {
        server.enqueue(MockResponse().setResponseCode(400).setBody("""{"error":"parent_id cannot be null"}"""))
        try {
            api.updateItem(3, buildJsonObject { put("title", "x"); put("end_date", kotlinx.serialization.json.JsonNull) })
            fail("expected ApiException")
        } catch (e: ApiException) {
            assertEquals(400, e.code)
            assertTrue(e.isClientError)
            assertEquals("parent_id cannot be null", e.message)
        }
        val req = server.takeRequest()
        assertEquals("PATCH", req.method)
        assertEquals("/api/items/3", req.path)
        assertEquals("""{"title":"x","end_date":null}""", req.body.readUtf8())
    }

    @Test
    fun reorderAndDependencyBodies() = runBlocking {
        server.enqueue(MockResponse().setResponseCode(204))
        server.enqueue(MockResponse().setResponseCode(204))
        api.reorder(listOf(5, 2))
        api.addDependency(1, 2)
        assertEquals("""{"ids":[5,2]}""", server.takeRequest().body.readUtf8())
        assertEquals("""{"blocker_id":1,"blocked_id":2}""", server.takeRequest().body.readUtf8())
    }

    // ---- behind the Burrow portal: an address with a path, and an API token

    @Test
    fun parsesAnAddressWithAPathAndKeepsItInEveryUrl() {
        for (typed in listOf("https://burrow.example.com:8443/planner", "https://burrow.example.com:8443/planner/", " https://burrow.example.com:8443/planner// ")) {
            val base = PlannerApi.parseBaseUrl(typed)!!
            assertEquals("https://burrow.example.com:8443/planner/", base.toString())
            // What PlannerApi.url() does with it.
            assertEquals(
                "https://burrow.example.com:8443/planner/api/users/3/scratch",
                base.newBuilder().addPathSegment("api").addPathSegment("users").addPathSegment("3").addPathSegment("scratch").build().toString(),
            )
        }
        // Nothing that is not an address of a server.
        assertNull(PlannerApi.parseBaseUrl("https://host/planner?x=1"))
        assertNull(PlannerApi.parseBaseUrl("https://user:secret@host/planner"))
    }

    @Test
    fun anAddressWithoutASchemeIsHttpsOnlyWhenThereIsATokenToSend() {
        assertEquals("http://planner.lan:8080/", PlannerApi.parseBaseUrl("planner.lan:8080").toString())
        assertEquals("https://burrow.example.com/planner/", PlannerApi.parseBaseUrl("burrow.example.com/planner", hasToken = true).toString())
        // Typed on purpose, it is honoured either way.
        assertEquals("http://10.8.0.1:8080/", PlannerApi.parseBaseUrl("http://10.8.0.1:8080", hasToken = true).toString())
        assertEquals("https://x.example/", PlannerApi.parseBaseUrl("https://x.example", hasToken = false).toString())
    }

    @Test
    fun theDisplayedAddressParsesBackToTheStoredOne() {
        val stored = listOf(
            "http://10.8.0.1:8080/" to false,
            "http://10.8.0.1:8080/" to true,
            "https://burrow.example.com:8443/planner/" to true,
            "https://burrow.example.com:8443/planner/" to false,
            "https://x.example/" to true,
        )
        for ((url, hasToken) in stored) {
            val shown = PlannerApi.displayAddress(url, hasToken)
            assertFalse("no trailing slash in $shown", shown.endsWith("/"))
            assertEquals(url, PlannerApi.parseBaseUrl(shown, hasToken).toString())
        }
        assertEquals("10.8.0.1:8080", PlannerApi.displayAddress("http://10.8.0.1:8080/"))
        assertEquals("https://burrow.example.com:8443/planner", PlannerApi.displayAddress("https://burrow.example.com:8443/planner/", hasToken = true))
        assertEquals("", PlannerApi.displayAddress(""))
    }

    @Test
    fun cleansTheTokenAsTyped() {
        assertEquals("abc-DEF_123.~", PlannerApi.cleanToken("  abc-DEF_123.~\n"))
        assertEquals("", PlannerApi.cleanToken("   "))
        assertNull(PlannerApi.cleanToken("two words"))
        assertNull(PlannerApi.cleanToken("line\nbreak"))
        assertNull(PlannerApi.cleanToken("tökén"))
    }

    /** Answers every call of the API with something its caller can read, and records the requests. */
    private fun answerEverything(): MutableList<RecordedRequest> {
        val seen = java.util.Collections.synchronizedList(ArrayList<RecordedRequest>())
        val item = """{"id":3,"type":"task","title":"x"}"""
        val attachment = """{"id":9,"item_id":3,"name":"a.txt"}"""
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                seen.add(request)
                val path = request.path!!.substringAfter("/api/")
                val json = MockResponse().setHeader("Content-Type", "application/json")
                return when {
                    path == "version" -> json.setBody("""{"version":"2.0.0"}""")
                    path == "users" -> json.setBody("""[{"id":1,"name":"Evan","color":"#4e79a7","short":"EL","hotkey":"e","created_at":"c","is_virtual":false}]""")
                    path.startsWith("users/") && path.endsWith("/scratch") || path == "scratch" -> json.setBody("""{"text":"t","updated_at":"u"}""")
                    path.startsWith("users/") && path.endsWith("/prefs") || path == "settings" -> json.setBody("""{"k":"v"}""")
                    path.startsWith("users/") -> json.setBody("""{"id":1,"name":"Evan","color":"#4e79a7","short":"E"}""")
                    path == "items" && request.method == "GET" -> json.setBody("[$item]")
                    path.endsWith("/history") -> json.setBody("[]")
                    path.endsWith("/attachments") -> json.setBody("[$attachment]")
                    path.startsWith("attachments/") && request.method == "GET" -> MockResponse().setBody("bytes")
                    path.startsWith("attachments/") && request.method == "POST" -> json.setBody(attachment)
                    request.method == "DELETE" || path == "order" || path.startsWith("dependencies") -> MockResponse().setResponseCode(204)
                    else -> json.setBody(item)
                }
            }
        }
        return seen
    }

    /** One call of every request the app can make (PlannerApi's whole surface). */
    private suspend fun callEverything(api: PlannerApi) {
        val dir = java.nio.file.Files.createTempDirectory("planner-api-test").toFile()
        val upload = java.io.File(dir, "a.txt").apply { writeText("hello") }
        api.probe()
        api.listUsers()
        api.updateUser(1, buildJsonObject { put("short", "E") })
        api.userPrefs(1)
        api.listItems()
        api.getItem(3)
        api.createItem(buildJsonObject { put("title", "x") })
        api.updateItem(3, buildJsonObject { put("title", "y") })
        api.deleteItem(3)
        api.restoreItem(3)
        api.history(3)
        api.reorder(listOf(3))
        api.addDependency(1, 3)
        api.removeDependency(1, 3)
        api.settings()
        api.updateSettings(mapOf("k" to "v"))
        api.listAttachments(3)
        api.uploadAttachment(3, upload, "a.txt", "text/plain")
        api.downloadAttachment(9, java.io.File(dir, "down.txt"))
        api.deleteAttachment(9)
        api.restoreAttachment(9)
        api.getScratch("global")
        api.putScratch("user:1", "t")
        assertEquals("bytes", java.io.File(dir, "down.txt").readText())
        dir.deleteRecursively()
    }

    @Test
    fun everyRequestCarriesTheTokenAndStaysUnderTheBasePath() = runBlocking {
        val seen = answerEverything()
        // With and without the trailing slash, as typed.
        for (typed in listOf(server.url("/planner").toString(), server.url("/planner/").toString())) {
            seen.clear()
            callEverything(PlannerApi(PlannerApi.parseBaseUrl(typed)!!, token = " s3cret-Token \n"))
            assertEquals(23, seen.size)
            for (r in seen) {
                assertTrue("${r.method} ${r.path} is not under /planner/api/", r.path!!.startsWith("/planner/api/"))
                assertEquals("${r.method} ${r.path}", "Bearer s3cret-Token", r.getHeader("Authorization"))
            }
        }
        assertTrue(seen.any { it.path == "/planner/api/version" })
        assertTrue(seen.any { it.path == "/planner/api/users/1/scratch" && it.method == "PUT" })
        assertTrue(seen.any { it.path == "/planner/api/items/3/attachments" && it.method == "POST" })
    }

    @Test
    fun withoutATokenNoAuthorizationHeaderIsSent() = runBlocking {
        val seen = answerEverything()
        callEverything(api) // setUp's: no token, no path, as against a 1.x server on the LAN
        assertEquals(23, seen.size)
        for (r in seen) {
            assertNull("${r.method} ${r.path}", r.getHeader("Authorization"))
            assertTrue(r.path!!.startsWith("/api/"))
        }
        // A token that could not be a header value is not sent either (Setup refuses it before it gets here).
        seen.clear()
        PlannerApi(PlannerApi.parseBaseUrl(server.url("/").toString())!!, token = "bad token").probe()
        assertNull(seen.single().getHeader("Authorization"))
    }

    @Test
    fun aRefusedTokenIsSaidInSoManyWords() = runBlocking {
        // The portal's answer to a request it cannot tell who is from.
        fun refuse() = server.enqueue(
            MockResponse().setResponseCode(401).setHeader("WWW-Authenticate", "Bearer").setBody("""{"error":"not logged in"}"""),
        )
        refuse()
        try {
            PlannerApi(PlannerApi.parseBaseUrl(server.url("/planner").toString())!!, token = "wrong").probe()
            fail("expected ApiException")
        } catch (e: ApiException) {
            assertEquals(401, e.code)
            assertTrue(e.isUnauthorized)
            assertEquals("the server refused the API token", e.message)
            assertFalse(e.message!!.contains("wrong"))
        }
        refuse()
        try {
            api.listUsers() // no token at all
            fail("expected ApiException")
        } catch (e: ApiException) {
            assertTrue(e.isUnauthorized)
            assertEquals("the server asks for an API token", e.message)
        }
        assertEquals("Bearer wrong", server.takeRequest().getHeader("Authorization"))
        assertNull(server.takeRequest().getHeader("Authorization"))
    }

    @Test
    fun usersAreReadWithWhatBurrowAddsAndRefusalsKeepTheirWords() = runBlocking {
        server.enqueue(
            MockResponse().setBody(
                """[{"id":1,"name":"Evan","color":"#4e79a7","short":"EL","hotkey":"e","created_at":"2026-12-01T00:00:00Z","is_virtual":false},
                    {"id":3,"name":"Joint","color":"#59a14f","short":"J","hotkey":"","created_at":"","is_virtual":true}]""",
            ),
        )
        val users = api.listUsers()
        assertEquals(listOf("Evan", "Joint"), users.map { it.name })
        assertEquals("J", users[1].short)

        server.enqueue(MockResponse().setResponseCode(405).setBody("""{"error":"users are managed in Burrow"}"""))
        try {
            api.updateUser(1, buildJsonObject { put("name", "Evan L") })
            fail("expected ApiException")
        } catch (e: ApiException) {
            assertEquals(405, e.code)
            assertTrue(e.isClientError)
            assertFalse(e.isUnauthorized)
            assertEquals("users are managed in Burrow", e.message)
        }
    }
}
