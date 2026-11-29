package com.briannunez.earshot.bridge

import com.briannunez.earshot.bridge.api.EngineConfig
import com.briannunez.earshot.bridge.api.EngineEvent
import com.briannunez.earshot.bridge.api.EngineEventKind
import com.briannunez.earshot.bridge.api.SearchHit
import com.briannunez.earshot.bridge.api.Segment
import com.briannunez.earshot.bridge.api.TranscriptionResult
import org.json.JSONArray
import org.json.JSONObject
import org.json.JSONTokener
import org.junit.Assert.assertEquals
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import java.io.File

/**
 * Checks the bridge against the shared fixtures in contract/wire, which the
 * Go and Swift tests read too. bridge/build.gradle.kts passes the directory.
 */
@RunWith(RobolectricTestRunner::class)
class ContractFixturesTest {
    private val directory =
        File(checkNotNull(System.getProperty("earshot.contractDir")) { "earshot.contractDir is not set" })

    private fun fixture(name: String): String = File(directory, name).readText()

    private val chunk = "01HZX3J8Y2B4C6D8E0F2G4H6J8-00000000"

    @Test
    fun configEncodesToTheFixture() {
        val config =
            EngineConfig(
                dataDir = "/var/mobile/earshot",
                deviceId = "device-1",
                serverUrl = "https://earshot.example.com",
                authToken = "token-123",
                sampleRate = 16_000,
                channels = 1,
                sharing = true,
            )
        assertEquals(parse(fixture("config.json")), parse(WireFormat.encodeConfig(config)))
    }

    @Test
    fun eventsDecodeFromTheFixture() {
        val array = JSONArray(fixture("events.json"))
        val events = List(array.length()) { WireFormat.decodeEvent(array.getJSONObject(it).toString()) { 0 } }
        assertEquals(
            listOf(
                EngineEvent(EngineEventKind.CHUNK_SAVED, chunk, "", 1_700_000_000_000),
                EngineEvent(EngineEventKind.CHUNK_UPLOADED, chunk, "", 1_700_000_001_000),
                EngineEvent(EngineEventKind.CHUNK_DELETED, chunk, "", 1_700_000_002_000),
                EngineEvent(EngineEventKind.TRANSCRIPT_SAVED, chunk, "device.apple.speech", 1_700_000_003_000),
                EngineEvent(EngineEventKind.ERROR, "", "upload failed", 1_700_000_004_000),
            ),
            events,
        )
    }

    @Test
    fun searchHitsDecodeFromTheFixture() {
        assertEquals(
            listOf(
                SearchHit(chunk, 1_700_000_000_000, 0, 800, "meet at the cafe"),
                SearchHit("01HZX3J8Y2B4C6D8E0F2G4H6J8-00000001", 1_700_000_030_000, 1_200, 2_400, "at noon"),
            ),
            WireFormat.decodeSearchHits(fixture("search_hits.json")),
        )
    }

    @Test
    fun transcriptionEncodesToTheFixture() {
        val result =
            TranscriptionResult(
                language = "en",
                model = "on-device-1",
                text = "meet at the cafe at noon",
                segments =
                    listOf(
                        Segment(startMs = 0, endMs = 800, text = "meet at the cafe", confidence = 0.9),
                        Segment(startMs = 1_200, endMs = 2_400, text = "at noon", confidence = 0.75),
                    ),
            )
        assertEquals(parse(fixture("transcriber_result.json")), parse(WireFormat.encodeTranscription(result)))
    }

    /** Converts a JSON document to plain values, so documents compare by value. */
    private fun parse(json: String): Any? = plain(JSONTokener(json).nextValue())

    private fun plain(value: Any?): Any? =
        when (value) {
            is JSONObject -> value.keys().asSequence().associateWith { plain(value.get(it)) }
            is JSONArray -> List(value.length()) { plain(value.get(it)) }
            is Int -> value.toLong()
            is Float -> value.toDouble()
            JSONObject.NULL -> null
            else -> value
        }
}
