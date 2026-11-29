package com.briannunez.earshot.bridge

import com.briannunez.earshot.bridge.api.EngineEventSink
import java.util.concurrent.atomic.AtomicReference

/**
 * Decodes the engine's event JSON and hands each event to the app's sink.
 *
 * The generated library may keep the relay alive after the engine closes,
 * so [close] drops the sink and everything it retains. Events that arrive
 * after [close] are dropped. A sink that throws loses that event, and the
 * throwable never reaches the Go thread that delivered it.
 */
internal class EventRelay(
    sink: EngineEventSink,
    private val nowMs: () -> Long = System::currentTimeMillis,
) {
    private val target = AtomicReference<EngineEventSink?>(sink)

    /** Whether the relay still holds its sink. */
    val isOpen: Boolean get() = target.get() != null

    fun deliver(json: String) {
        val sink = target.get() ?: return
        val event = WireFormat.decodeEvent(json, nowMs)
        runCatching { sink.onEvent(event) }
    }

    fun close() = target.set(null)
}
