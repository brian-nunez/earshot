package com.briannunez.earshot.bridge

/** Records every call and lets a test script results and failures. */
internal class FakeNativeEngine : NativeEngine {
    val calls = mutableListOf<String>()
    var transcriber: NativeTranscriber? = null
    var searchResult: String = "[]"
    var failure: Exception? = null
    val pushed = mutableListOf<ByteArray>()

    private fun record(call: String) {
        calls += call
        failure?.let { throw it }
    }

    override fun registerTranscriber(transcriber: NativeTranscriber) {
        record("registerTranscriber")
        this.transcriber = transcriber
    }

    override fun start() = record("start")

    override fun pushPcm(pcm: ByteArray) {
        record("pushPcm")
        pushed += pcm
    }

    override fun stop() = record("stop")

    override fun setSharing(enabled: Boolean) = record("setSharing($enabled)")

    override fun search(
        query: String,
        limit: Long,
    ): String {
        record("search($query,$limit)")
        return searchResult
    }

    override fun audioFocusLost() = record("audioFocusLost")

    override fun audioFocusGained() = record("audioFocusGained")

    override fun close() = record("close")
}
