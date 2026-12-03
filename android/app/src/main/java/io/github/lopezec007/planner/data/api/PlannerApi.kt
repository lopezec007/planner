// The server's JSON API over OkHttp. Every network request of the app goes
// through here, to the one base URL the user configured (README: "Network
// policy"), carrying the token when there is one (BearerAuth): the API token
// typed in Setup, or the one the Burrow app gives (Credentials). Network
// failures surface as IOException, HTTP errors as ApiException; callers
// decide what is retryable.
package io.github.lopezec007.planner.data.api

import io.github.lopezec007.planner.data.model.ScratchScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlinx.serialization.decodeFromString
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonPrimitive
import okhttp3.Authenticator
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.Interceptor
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.MultipartBody
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.asRequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import okhttp3.Route
import java.io.File
import java.io.IOException
import java.util.concurrent.TimeUnit

/** An HTTP error answer: [code] and the server's "error" message. */
class ApiException(val code: Int, message: String) : Exception(message) {
    /** 4xx: the request itself is wrong and will not succeed on retry. */
    val isClientError get() = code in 400..499

    /**
     * 401: the server (the Burrow portal in front of it) does not know who
     * is asking: the API token is missing, mistyped or was deleted. Nothing
     * is wrong with the request itself; it will succeed once the token is.
     */
    val isUnauthorized get() = code == 401

    /**
     * 502 to 504: the portal answered, but the planner behind it did not
     * (it is restarting, or being updated). As good as offline.
     */
    val isGatewayError get() = code in 502..504

    companion object {
        const val TOKEN_REFUSED = "the server refused the API token"
        const val TOKEN_MISSING = "the server asks for an API token"
    }
}

/**
 * Where the token of a request comes from, and what is done when the server
 * refuses it. A token typed in Setup is a [FixedToken]; the one the Burrow
 * app gives can be replaced while the app runs (burrow/BurrowLink.kt).
 */
interface Credentials {
    /** The token to send now; "" for none. */
    fun token(): String

    /**
     * The server answered 401 to a request that carried [refused] ("" when
     * it carried none). Returns another token to try that request with,
     * once, or null when there is none to be had. Called on the thread the
     * request is made on, never the main one; it may block.
     */
    fun renew(refused: String): String? = null

    /** What a 401 that could not be put right is called (ApiException's message). */
    fun refusedMessage(): String = if (token().isEmpty()) ApiException.TOKEN_MISSING else ApiException.TOKEN_REFUSED
}

/** The token typed in Setup: it is what it is until Setup changes it. */
class FixedToken(token: String) : Credentials {
    private val token = PlannerApi.cleanToken(token).orEmpty()
    override fun token() = token
}

/**
 * Adds "Authorization: Bearer <token>" to every request. With no token
 * nothing is added, which is what a 1.x server on the LAN expects. (When a
 * redirect leads to another host or scheme, OkHttp drops the header itself.)
 */
class BearerAuth(private val credentials: Credentials) : Interceptor {
    constructor(token: String) : this(FixedToken(token))

    override fun intercept(chain: Interceptor.Chain): Response {
        val token = credentials.token()
        if (token.isEmpty()) return chain.proceed(chain.request())
        return chain.proceed(chain.request().newBuilder().header("Authorization", "Bearer $token").build())
    }
}

/**
 * What OkHttp asks when the server answers 401: the request once more with
 * the token [Credentials.renew] gives, or nothing (and the 401 stands) when
 * it gives none, the same one, or this already is that second try.
 */
class RenewOn401(private val credentials: Credentials) : Authenticator {
    override fun authenticate(route: Route?, response: Response): Request? {
        if (response.priorResponse != null) return null
        val sent = response.request.header("Authorization")?.removePrefix("Bearer ").orEmpty()
        val next = credentials.renew(sent)
        if (next.isNullOrEmpty() || next == sent) return null
        return response.request.newBuilder().header("Authorization", "Bearer $next").build()
    }
}

class PlannerApi(val baseUrl: HttpUrl, private val credentials: Credentials, client: OkHttpClient? = null) {
    constructor(baseUrl: HttpUrl, token: String = "", client: OkHttpClient? = null) : this(baseUrl, FixedToken(token), client)

    private val json = Json { ignoreUnknownKeys = true; coerceInputValues = true }
    private val jsonType = "application/json; charset=utf-8".toMediaType()

    // Every request of this class goes through this one client (the probe's
    // is derived from it), so the token is on all of them, and a refused one
    // is renewed for all of them.
    private val client: OkHttpClient = (
        client ?: OkHttpClient.Builder()
            .connectTimeout(8, TimeUnit.SECONDS)
            .readTimeout(30, TimeUnit.SECONDS)
            .writeTimeout(120, TimeUnit.SECONDS)
            .build()
        ).newBuilder().addInterceptor(BearerAuth(credentials)).authenticator(RenewOn401(credentials)).build()

    /** A client with short timeouts for the reachability probe. */
    private val probeClient: OkHttpClient by lazy {
        this.client.newBuilder()
            .connectTimeout(3, TimeUnit.SECONDS)
            .readTimeout(3, TimeUnit.SECONDS)
            .build()
    }

    companion object {
        /**
         * Builds the base URL from what the user typed: "10.0.0.2:8080",
         * "http://planner.lan/", "planner:8080", or, behind the Burrow
         * portal, an address with the app's path:
         * "https://burrow.example.com/planner". Returns null when it cannot
         * be parsed. Only http and https are accepted. An address typed
         * without a scheme is http, unless there is a token to send
         * ([hasToken]): a token is not sent in the clear unless "http://"
         * was typed on purpose.
         */
        fun parseBaseUrl(text: String, hasToken: Boolean = false): HttpUrl? {
            var s = text.trim().trimEnd('/')
            if (s.isEmpty()) return null
            if (!s.contains("://")) s = (if (hasToken) "https://" else "http://") + s
            val url = s.toHttpUrlOrNull() ?: return null
            if (url.scheme != "http" && url.scheme != "https") return null
            if (url.query != null || url.fragment != null || url.username.isNotEmpty() || url.password.isNotEmpty()) return null
            return url.newBuilder().addPathSegment("").build() // trailing slash
        }

        /**
         * The stored base URL as something short to type, and such that
         * [parseBaseUrl] with the same [hasToken] gives it back: no trailing
         * slash, and no "http://" when that is what an address without a
         * scheme means (no token). "https://" always shows.
         */
        fun displayAddress(stored: String, hasToken: Boolean = false): String {
            val s = stored.trim().trimEnd('/')
            return if (hasToken) s else s.removePrefix("http://")
        }

        /**
         * The API token as typed or pasted, without the white space around
         * it; "" for none. Null when it could not be sent as a header (a
         * space or line break inside, or anything but printable ASCII).
         */
        fun cleanToken(text: String): String? {
            val t = text.trim()
            return if (t.all { it.code in 0x21..0x7e }) t else null
        }
    }

    private fun url(vararg segments: String, query: Map<String, String> = emptyMap()): HttpUrl {
        val b = baseUrl.newBuilder().addPathSegment("api")
        for (s in segments) b.addPathSegment(s)
        for ((k, v) in query) b.addQueryParameter(k, v)
        return b.build()
    }

    private fun jsonBody(obj: JsonObject): RequestBody = obj.toString().toRequestBody(jsonType)

    private suspend fun exec(req: Request, client: OkHttpClient = this.client): Response = withContext(Dispatchers.IO) {
        val res = client.newCall(req).execute()
        if (!res.isSuccessful) {
            val body = try { res.body?.string().orEmpty() } catch (_: IOException) { "" }
            res.close()
            val msg = if (res.code == 401) {
                // The portal's own words ("not logged in") are about browsers.
                credentials.refusedMessage()
            } else try {
                json.decodeFromString<ErrorDto>(body).error.ifBlank { "HTTP ${res.code}" }
            } catch (_: Exception) {
                "HTTP ${res.code}"
            }
            throw ApiException(res.code, msg)
        }
        res
    }

    private suspend inline fun <reified T> call(req: Request): T {
        val res = exec(req)
        return withContext(Dispatchers.IO) {
            res.use { r ->
                val text = r.body?.string().orEmpty()
                json.decodeFromString<T>(text)
            }
        }
    }

    private suspend fun callUnit(req: Request) {
        exec(req).close()
    }

    // ---- reachability

    /** GET /api/version with short timeouts; throws IOException when the server cannot be seen. */
    suspend fun probe(): VersionDto {
        val res = exec(Request.Builder().url(url("version")).get().build(), probeClient)
        return withContext(Dispatchers.IO) { res.use { json.decodeFromString<VersionDto>(it.body?.string().orEmpty()) } }
    }

    // ---- users

    // Users are Burrow's: the server lists them, and only what is Planner's
    // own about one (the chip label) can be changed here.

    suspend fun listUsers(): List<UserDto> = call(Request.Builder().url(url("users")).get().build())

    /** PATCH /api/users/{id}; [body] may hold "short" only (name and color are refused, 405). */
    suspend fun updateUser(id: Long, body: JsonObject): UserDto =
        call(Request.Builder().url(url("users", id.toString())).patch(jsonBody(body)).build())

    // ---- items

    suspend fun listItems(): List<ItemDto> = call(Request.Builder().url(url("items")).get().build())

    suspend fun getItem(id: Long): ItemDto = call(Request.Builder().url(url("items", id.toString())).get().build())

    suspend fun createItem(body: JsonObject): ItemDto =
        call(Request.Builder().url(url("items")).post(jsonBody(body)).build())

    suspend fun updateItem(id: Long, body: JsonObject): ItemDto =
        call(Request.Builder().url(url("items", id.toString())).patch(jsonBody(body)).build())

    suspend fun deleteItem(id: Long) =
        callUnit(Request.Builder().url(url("items", id.toString())).delete().build())

    suspend fun restoreItem(id: Long): ItemDto =
        call(Request.Builder().url(url("items", id.toString(), "restore")).post(ByteArray(0).toRequestBody(null)).build())

    suspend fun history(id: Long): List<StatusChangeDto> =
        call(Request.Builder().url(url("items", id.toString(), "history")).get().build())

    suspend fun reorder(ids: List<Long>) {
        val body = buildJsonObject { put("ids", JsonArray(ids.map { JsonPrimitive(it) })) }
        callUnit(Request.Builder().url(url("order")).put(jsonBody(body)).build())
    }

    // ---- dependencies

    suspend fun addDependency(blockerId: Long, blockedId: Long) {
        val body = buildJsonObject { put("blocker_id", blockerId); put("blocked_id", blockedId) }
        callUnit(Request.Builder().url(url("dependencies")).post(jsonBody(body)).build())
    }

    suspend fun removeDependency(blockerId: Long, blockedId: Long) =
        callUnit(Request.Builder().url(url("dependencies", blockerId.toString(), blockedId.toString())).delete().build())

    // ---- settings

    suspend fun settings(): Map<String, String> = call(Request.Builder().url(url("settings")).get().build())

    suspend fun updateSettings(values: Map<String, String>): Map<String, String> {
        val body = buildJsonObject { for ((k, v) in values) put(k, v) }
        return call(Request.Builder().url(url("settings")).patch(jsonBody(body)).build())
    }

    // ---- attachments

    suspend fun listAttachments(itemId: Long): List<AttachmentDto> =
        call(Request.Builder().url(url("items", itemId.toString(), "attachments")).get().build())

    /** Uploads one file as a "file" part; the server answers with the created metadata. */
    suspend fun uploadAttachment(itemId: Long, file: File, name: String, contentType: String): List<AttachmentDto> {
        val type = (contentType.ifBlank { "application/octet-stream" }).toMediaType()
        val body = MultipartBody.Builder().setType(MultipartBody.FORM)
            .addFormDataPart("file", name, file.asRequestBody(type))
            .build()
        return call(Request.Builder().url(url("items", itemId.toString(), "attachments")).post(body).build())
    }

    /** Streams the attachment's bytes into [dest] (replacing it). */
    suspend fun downloadAttachment(id: Long, dest: File) {
        val res = exec(Request.Builder().url(url("attachments", id.toString())).get().build())
        withContext(Dispatchers.IO) {
            res.use { r ->
                val tmp = File(dest.parentFile, dest.name + ".part")
                r.body!!.byteStream().use { input -> tmp.outputStream().use { input.copyTo(it) } }
                if (!tmp.renameTo(dest)) {
                    dest.delete()
                    tmp.renameTo(dest)
                }
            }
        }
    }

    suspend fun deleteAttachment(id: Long) =
        callUnit(Request.Builder().url(url("attachments", id.toString())).delete().build())

    suspend fun restoreAttachment(id: Long): AttachmentDto =
        call(Request.Builder().url(url("attachments", id.toString(), "restore")).post(ByteArray(0).toRequestBody(null)).build())

    // ---- scratch pads

    /** /api/scratch for the shared pad, /api/users/{id}/scratch for a user's own. */
    private fun scratchUrl(scope: String): HttpUrl {
        val userId = ScratchScope.userId(scope)
        return if (userId == null) url("scratch") else url("users", userId.toString(), "scratch")
    }

    suspend fun getScratch(scope: String): ScratchDto = call(Request.Builder().url(scratchUrl(scope)).get().build())

    /** Replaces the pad's text (last writer wins; the server caps it at 1 MiB). */
    suspend fun putScratch(scope: String, text: String): ScratchDto =
        call(Request.Builder().url(scratchUrl(scope)).put(jsonBody(buildJsonObject { put("text", text) })).build())

    // ---- prefs (unused by the phone UI, kept for completeness)

    suspend fun userPrefs(id: Long): Map<String, String> =
        call(Request.Builder().url(url("users", id.toString(), "prefs")).get().build())
}

/** Reads a string field of a JSON object, or null. */
fun JsonObject.string(key: String): String? = this[key]?.let { el ->
    if (el is JsonPrimitive && el.isString) el.content else null
}

internal fun JsonObject.obj(key: String): JsonObject? = this[key]?.let { it as? JsonObject }?.jsonObject
internal fun JsonObject.long(key: String): Long? = this[key]?.let { (it as? JsonPrimitive)?.jsonPrimitive?.content?.toLongOrNull() }
