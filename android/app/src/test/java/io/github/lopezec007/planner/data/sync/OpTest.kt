package io.github.lopezec007.planner.data.sync

import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test

class OpTest {
    @Test
    fun roundTripsEveryKind() {
        val ops = listOf(
            Op.CreateItem(-5, buildJsonObject { put("type", "task"); put("title", "x"); put("parent_id", -3L) }),
            Op.PatchItem(7, buildJsonObject { put("title", "y") }),
            Op.DeleteItem(7), Op.RestoreItem(7), Op.Reorder(listOf(1, 2, 3)),
            Op.AddDependency(1, 2), Op.RemoveDependency(1, 2),
            Op.UploadAttachment(-9, 7, "/tmp/x.jpg", "x.jpg", "image/jpeg"),
            Op.DeleteAttachment(4), Op.RestoreAttachment(4),
            Op.PatchSettings(mapOf("week_start" to "1")),
            Op.CreateUser(-2, buildJsonObject { put("name", "Amy") }), Op.PatchUser(2, buildJsonObject { put("color", "#000000") }), Op.DeleteUser(2),
            Op.PutScratch("global", "line one\n\tline \"two\" ✓"), Op.PutScratch("user:7", ""),
        )
        for (op in ops) assertEquals(op, Op.decode(Op.encode(op)))
        assertTrue(Op.encode(ops[0]).contains("\"kind\":\"create_item\""))
    }

    @Test
    fun remapsItemIdsEverywhere() {
        val create = Op.CreateItem(-5, buildJsonObject { put("type", "task"); put("parent_id", -3L) })
        assertEquals(JsonPrimitive(42L), (create.remapItem(-3, 42) as Op.CreateItem).body["parent_id"])

        val patch = Op.PatchItem(-5, buildJsonObject { put("parent_id", -3L); put("owner_id", -3L) })
        val r = patch.remapItem(-5, 10).remapItem(-3, 42) as Op.PatchItem
        assertEquals(10L, r.id)
        assertEquals(JsonPrimitive(42L), r.body["parent_id"])
        assertEquals(JsonPrimitive(-3L), r.body["owner_id"]) // a user id, untouched by an item remap

        assertEquals(Op.Reorder(listOf(1, 42, 3)), Op.Reorder(listOf(1, -3, 3)).remapItem(-3, 42))
        assertEquals(Op.AddDependency(42, 2), Op.AddDependency(-3, 2).remapItem(-3, 42))
        assertEquals(Op.UploadAttachment(-9, 42, "/p", "n", "t"), Op.UploadAttachment(-9, -3, "/p", "n", "t").remapItem(-3, 42))
        val untouched = Op.DeleteUser(-3)
        assertSame(untouched, untouched.remapItem(-3, 42))
    }

    @Test
    fun dropsAUserThatWillNeverExist() {
        // -2 was created offline by 1.1; users are Burrow's now (SyncEngine discards the create).
        val patch = Op.PatchItem(5, buildJsonObject { put("assignee_id", -2L); put("owner_id", 3L); put("parent_id", -2L) })
        val r = patch.withoutUser(-2) as Op.PatchItem
        assertFalse(r.body.containsKey("assignee_id"))
        assertEquals(JsonPrimitive(3L), r.body["owner_id"])      // another user: kept
        assertEquals(JsonPrimitive(-2L), r.body["parent_id"])    // an item id, untouched
        val create = Op.CreateItem(-7, buildJsonObject { put("title", "x"); put("owner_id", -2L) })
        assertEquals(buildJsonObject { put("title", "x") }, (create.withoutUser(-2) as Op.CreateItem).body)
        assertSame(patch, patch.withoutUser(-9))
        val cleared = Op.PatchItem(5, buildJsonObject { put("owner_id", kotlinx.serialization.json.JsonNull) })
        assertSame(cleared, cleared.withoutUser(-2))             // clearing an owner is not a reference to anyone
    }

    @Test
    fun readsWhatAQueueWrittenBy11Holds() {
        // The payloads as 1.1 stored them: still decoded, so that they can be discarded.
        assertEquals(
            Op.CreateUser(-2, buildJsonObject { put("name", "Amy"); put("color", "#4e79a7") }),
            Op.decode("""{"kind":"create_user","localId":-2,"body":{"name":"Amy","color":"#4e79a7"}}"""),
        )
        assertEquals(
            Op.PatchUser(1, buildJsonObject { put("name", "Evan L"); put("short", "E") }),
            Op.decode("""{"kind":"patch_user","id":1,"body":{"name":"Evan L","short":"E"}}"""),
        )
        assertEquals(Op.DeleteUser(4), Op.decode("""{"kind":"delete_user","id":4}"""))
    }

    @Test
    fun mentionsItem() {
        assertTrue(Op.PatchItem(5, buildJsonObject { }).mentionsItem(5))
        assertTrue(Op.CreateItem(-1, buildJsonObject { put("parent_id", 5L) }).mentionsItem(5))
        assertTrue(Op.Reorder(listOf(1, 5)).mentionsItem(5))
        assertFalse(Op.PatchSettings(emptyMap()).mentionsItem(5))
        assertFalse(Op.DeleteItem(6).mentionsItem(5))
        assertFalse(Op.PutScratch("global", "5").mentionsItem(5))
    }

    @Test
    fun scratchOpsAreUntouchedByRemaps() {
        val op = Op.PutScratch("user:-2", "x")
        assertSame(op, op.remapItem(-2, 9))
        assertSame(op, op.withoutUser(-2))  // the scope is fixed when the op is made
        assertEquals("scratch pad user:-2", op.describe())
    }
}
