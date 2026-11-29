package com.briannunez.earshot.bridge

import com.briannunez.earshot.bridge.api.EngineConfig
import com.briannunez.earshot.bridge.api.EngineEvent
import com.briannunez.earshot.bridge.api.EngineEventKind
import com.briannunez.earshot.bridge.api.SearchHit
import com.briannunez.earshot.bridge.api.TranscriptionResult
import org.json.JSONArray
import org.json.JSONException
import org.json.JSONObject

/**
 * JSON encoding of the engine contract in contract/wire. Field names match
 * the Go engine's JSON tags.
 *
 * Decoding is strict and matches the Swift bridge: every field is required,
 * strings must be strings, and integers must be integers. A null search
 * result decodes as an empty list, which is how the engine sends no hits.
 */
internal object WireFormat {
    fun encodeConfig(config: EngineConfig): String =
        JSONObject()
            .put("data_dir", config.dataDir)
            .put("device_id", config.deviceId)
            .put("server_url", config.serverUrl)
            .put("auth_token", config.authToken)
            .put("sample_rate", config.sampleRate)
            .put("channels", config.channels)
            .put("sharing", config.sharing)
            .toString()

    /**
     * Decodes one engine event. A document that does not match the event
     * contract, including an unknown kind, becomes an [EngineEventKind.ERROR]
     * event stamped with [nowMs] that describes why, so no event is dropped.
     */
    fun decodeEvent(
        json: String,
        nowMs: () -> Long = System::currentTimeMillis,
    ): EngineEvent {
        if (json.isEmpty()) return failure("engine sent an empty event", nowMs())
        return try {
            val obj = JSONObject(json)
            val wire = obj.requireString("kind")
            EngineEvent(
                kind = EngineEventKind.fromWire(wire) ?: throw JSONException("unknown event kind \"$wire\""),
                chunkId = obj.requireString("chunk_id"),
                message = obj.requireString("message"),
                atMs = obj.requireLong("at_ms"),
            )
        } catch (e: JSONException) {
            failure("engine sent an undecodable event: ${e.message}", nowMs())
        }
    }

    fun encodeTranscription(result: TranscriptionResult): String {
        val segments = JSONArray()
        result.segments.forEach { segment ->
            segments.put(
                JSONObject()
                    .put("start_ms", segment.startMs)
                    .put("end_ms", segment.endMs)
                    .put("text", segment.text)
                    .put("confidence", segment.confidence),
            )
        }
        return JSONObject()
            .put("language", result.language)
            .put("model", result.model)
            .put("text", result.text)
            .put("segments", segments)
            .toString()
    }

    /** Decodes search results. Throws [JSONException] when [json] does not match the contract. */
    fun decodeSearchHits(json: String): List<SearchHit> {
        if (json.trim() == "null") return emptyList()
        val array = JSONArray(json)
        return List(array.length()) { index ->
            val obj = array.getJSONObject(index)
            SearchHit(
                chunkId = obj.requireString("chunk_id"),
                startedAtMs = obj.requireLong("started_at_ms"),
                startMs = obj.requireLong("start_ms"),
                endMs = obj.requireLong("end_ms"),
                text = obj.requireString("text"),
            )
        }
    }

    private fun failure(
        message: String,
        atMs: Long,
    ) = EngineEvent(EngineEventKind.ERROR, chunkId = "", message = message, atMs = atMs)

    private fun JSONObject.requireString(name: String): String =
        when (val value = opt(name)) {
            null -> throw JSONException("missing \"$name\"")
            is String -> value
            else -> throw JSONException("\"$name\" is not a string")
        }

    private fun JSONObject.requireLong(name: String): Long =
        when (val value = opt(name)) {
            null -> throw JSONException("missing \"$name\"")
            is Int -> value.toLong()
            is Long -> value
            else -> throw JSONException("\"$name\" is not an integer")
        }
}
