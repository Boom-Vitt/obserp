package org.boombignose.bbnmobile

import java.io.File

object ObserpBridge {
    private var loaded = false

    init {
        try {
            System.loadLibrary("obserpd_mobile")
            loaded = true
        } catch (_: UnsatisfiedLinkError) {
            loaded = false
        }
    }

    val isAvailable: Boolean
        get() = loaded

    @JvmStatic
    external fun nativeStart(dataDir: String): String

    @JvmStatic
    external fun nativeBaseURL(): String

    @JvmStatic
    external fun nativeServerOrigin(): String

    @JvmStatic
    external fun nativeVersion(): String

    @JvmStatic
    external fun nativeStop()

    fun startEntryURL(filesDir: File): Result<String> {
        if (!loaded) {
            return Result.failure(IllegalStateException("libobserpd_mobile.so not bundled; run packaging/mobile/build-android-jni.sh"))
        }
        val dir = File(filesDir, "obserp").apply { mkdirs() }
        val raw = nativeStart(dir.absolutePath)
        return if (raw.startsWith("ERR:")) {
            Result.failure(RuntimeException(raw.removePrefix("ERR:")))
        } else {
            Result.success(raw)
        }
    }
}
