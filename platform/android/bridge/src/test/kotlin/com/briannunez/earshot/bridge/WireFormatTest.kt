package com.briannunez.earshot.bridge

import com.briannunez.earshot.bridge.api.EngineConfig
import com.briannunez.earshot.bridge.api.EngineEvent
import com.briannunez.earshot.bridge.api.EngineEventKind
import com.briannunez.earshot.bridge.api.SearchHit
import com.briannunez.earshot.bridge.api.Segment
import com.briannunez.earshot.bridge.api.TranscriptionResult
import org.json.JSONException
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner

@RunWith(RobolectricTestRunner::class)
class WireFormatTest {
    private val now = 1_700_000_009_000L

    @Test
    fun configUsesTheEngineFieldNames() {
        val config =
            EngineConfig(
                dataDir = "/data/earshot",
                deviceId = "device-1",
                serverUrl = "https://example.test",
                authToken = "token",
                sampleRate = 48_000,
                channels = 2,
                sharing = true,
            )
        val obj = JSONObject(WireFormat.encodeConfig(config))
        assertEquals(
            setOf("data_dir", "device_id", "server_url", "auth_token", "sample_rate", "channels", "sharing"),
            obj.keys().asSequence().toSet(),
        )
        assertEquals(48_000, obj.getInt("sample_rate"))
        assertEquals(2, obj.getInt("channels"))
    }

    @Test
    fun configPassesValuesTheEngineValidates() {
        // The engine owns validation, as it does for the Swift bridge.
        val config = EngineConfig("/data", "d", "", "", sampleRate = 0, channels = 0, sharing = false)
        val obj = JSONObject(WireFormat.encodeConfig(config))
        assertEquals(0, obj.getInt("sample_rate"))
        assertEquals(0, obj.getInt("channels"))
    }

    @Test
    fun eventDecodesEveryKind() {
        EngineEventKind.entries.forEach { kind ->
            val json = """{"kind":"${kind.wire}","chunk_id":"c1","message":"m","at_ms":1700000000123}"""
            assertEquals(EngineEvent(kind, "c1", "m", 1_700_000_000_123), WireFormat.decodeEvent(json) { now })
        }
    }

    @Test
    fun emptyEventBecomesError() {
        assertEquals(
            EngineEvent(EngineEventKind.ERROR, "", "engine sent an empty event", now),
            WireFormat.decodeEvent("") { now },
        )
    }

    /** The same documents the Swift bridge rejects in JSONContractTests. */
    @Test
    fun malformedEventsBecomeErrors() {
        listOf(
            """{"kind":"chunk_exploded","chunk_id":"","message":"","at_ms":1}""",
            """{"kind":"chunk_saved","chunk_id":"","message":""}""",
            """{"kind":"chunk_saved","message":"","at_ms":1}""",
            """{"kind":"chunk_saved","chunk_id":"","at_ms":1}""",
            """{"chunk_id":"","message":"","at_ms":1}""",
            """{"kind":"chunk_saved","chunk_id":null,"message":"","at_ms":1}""",
            """{"kind":"chunk_saved","chunk_id":"","message":"","at_ms":"soon"}""",
            """{"kind":"chunk_saved","chunk_id":"","message":"","at_ms":1.5}""",
            "not json",
        ).forEach { json ->
            val event = WireFormat.decodeEvent(json) { now }
            assertEquals(json, EngineEventKind.ERROR, event.kind)
            assertEquals(json, "", event.chunkId)
            assertEquals(json, now, event.atMs)
            assertTrue(event.message, event.message.startsWith("engine sent an undecodable event: "))
        }
    }

    @Test
    fun unknownKindIsNamedInTheError() {
        val event = WireFormat.decodeEvent("""{"kind":"chunk_exploded","chunk_id":"c9","message":"boom","at_ms":5}""") { now }
        assertEquals("engine sent an undecodable event: unknown event kind \"chunk_exploded\"", event.message)
    }

    @Test
    fun malformedEventUsesTheWallClockByDefault() {
        val before = System.currentTimeMillis()
        val event = WireFormat.decodeEvent("{")
        assertTrue(event.atMs >= before)
    }

    @Test
    fun transcriptionUsesTheEngineFieldNames() {
        val result =
            TranscriptionResult(
                language = "en",
                model = "whisper-small",
                text = "hello world",
                segments = listOf(Segment(startMs = 500, endMs = 1_000, text = "world", confidence = 0.5)),
            )
        val obj = JSONObject(WireFormat.encodeTranscription(result))
        assertEquals(setOf("language", "model", "text", "segments"), obj.keys().asSequence().toSet())
        val segment = obj.getJSONArray("segments").getJSONObject(0)
        assertEquals(setOf("start_ms", "end_ms", "text", "confidence"), segment.keys().asSequence().toSet())
    }

    @Test
    fun transcriptionWithoutSegmentsEncodesEmptyArray() {
        val obj = JSONObject(WireFormat.encodeTranscription(TranscriptionResult("en", "m", "", emptyList())))
        assertEquals(0, obj.getJSONArray("segments").length())
    }

    @Test
    fun searchHitsDecode() {
        val json = """[{"chunk_id":"c1","started_at_ms":1700000000000,"start_ms":100,"end_ms":900,"text":"hello"}]"""
        assertEquals(listOf(SearchHit("c1", 1_700_000_000_000, 100, 900, "hello")), WireFormat.decodeSearchHits(json))
    }

    @Test
    fun searchHitsRequireEveryField() {
        listOf(
            """[{"chunk_id":"c2","text":"bare"}]""",
            """[{"started_at_ms":1,"start_ms":1,"end_ms":2,"text":"t"}]""",
            """[{"chunk_id":"c","started_at_ms":1,"start_ms":1,"end_ms":2}]""",
            """[{"chunk_id":null,"started_at_ms":1,"start_ms":1,"end_ms":2,"text":"t"}]""",
            """[{"chunk_id":"c","started_at_ms":"1","start_ms":1,"end_ms":2,"text":"t"}]""",
            """[{"chunk_id":"c","started_at_ms":1,"start_ms":1.5,"end_ms":2,"text":"t"}]""",
        ).forEach { json ->
            assertThrows(json, JSONException::class.java) { WireFormat.decodeSearchHits(json) }
        }
    }

    @Test
    fun nullSearchResultIsEmpty() {
        assertEquals(emptyList<SearchHit>(), WireFormat.decodeSearchHits(" null "))
        assertEquals(emptyList<SearchHit>(), WireFormat.decodeSearchHits("[]"))
    }

    @Test
    fun malformedSearchResultThrows() {
        assertThrows(JSONException::class.java) { WireFormat.decodeSearchHits("{}") }
    }
}
