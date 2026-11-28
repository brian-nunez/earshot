package com.briannunez.earshot.bridge.api

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ModelsTest {
    private fun config(
        authToken: String = "secret-token",
        sampleRate: Int = 16_000,
        channels: Int = 1,
    ) = EngineConfig(
        dataDir = "/data/earshot",
        deviceId = "device-1",
        serverUrl = "https://example.test",
        authToken = authToken,
        sampleRate = sampleRate,
        channels = channels,
        sharing = false,
    )

    @Test
    fun configToStringHidesAuthToken() {
        val text = config().toString()
        assertFalse(text.contains("secret-token"))
        assertTrue(text.contains("authToken=<redacted>"))
        assertTrue(text.contains("sampleRate=16000"))
    }

    @Test
    fun configToStringShowsEmptyAuthTokenAsEmpty() {
        assertTrue(config(authToken = "").toString().contains("authToken=,"))
    }

    @Test
    fun configLeavesValidationToTheEngine() {
        // The Go engine validates the format for both bridges, so the model
        // accepts any value and the engine reports the error at create time.
        val config = config(sampleRate = 0, channels = -1)
        assertEquals(0, config.sampleRate)
        assertEquals(-1, config.channels)
    }

    @Test
    fun eventKindWireNamesMatchTheEngineContract() {
        val expected =
            mapOf(
                EngineEventKind.CHUNK_SAVED to "chunk_saved",
                EngineEventKind.CHUNK_UPLOADED to "chunk_uploaded",
                EngineEventKind.CHUNK_DELETED to "chunk_deleted",
                EngineEventKind.TRANSCRIPT_SAVED to "transcript_saved",
                EngineEventKind.ERROR to "error",
            )
        assertEquals(expected.keys, EngineEventKind.entries.toSet())
        expected.forEach { (kind, wire) ->
            assertEquals(wire, kind.wire)
            assertEquals(kind, EngineEventKind.fromWire(wire))
        }
    }

    @Test
    fun eventKindFromUnknownWireIsNull() {
        assertNull(EngineEventKind.fromWire("chunk_exploded"))
    }

    @Test
    fun engineExceptionKeepsMessageAndCause() {
        val cause = IllegalStateException("go error")
        val error = EngineException("start failed", cause)
        assertEquals("start failed", error.message)
        assertEquals(cause, error.cause)
        assertNull(EngineException("no cause").cause)
    }
}
