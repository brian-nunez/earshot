package com.briannunez.earshot.bridge

import java.lang.ref.WeakReference

private const val COLLECTION_ATTEMPTS = 50

/**
 * Asks the collector to run until [reference] is cleared. Returns false when
 * the referent is still reachable after every attempt.
 */
internal fun awaitRelease(reference: WeakReference<*>): Boolean {
    repeat(COLLECTION_ATTEMPTS) {
        if (reference.get() == null) return true
        System.gc()
    }
    return reference.get() == null
}
