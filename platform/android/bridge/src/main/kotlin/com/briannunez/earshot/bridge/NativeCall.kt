package com.briannunez.earshot.bridge

import com.briannunez.earshot.bridge.api.EngineException

/**
 * Runs one call into the generated library and turns any failure into an
 * [EngineException] named after [operation].
 *
 * Generated methods declare `throws Exception`, so this is the one place
 * that catches the general type.
 */
internal inline fun <T> nativeCall(
    operation: String,
    block: () -> T,
): T =
    try {
        block()
    } catch (e: EngineException) {
        throw e
    } catch (e: Exception) {
        throw EngineException("$operation: ${e.message ?: e.javaClass.name}", e)
    }
