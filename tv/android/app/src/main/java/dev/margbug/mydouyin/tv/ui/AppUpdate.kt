package dev.margbug.mydouyin.tv.ui

import android.content.Context
import dev.margbug.mydouyin.tv.BuildConfig
import dev.margbug.mydouyin.tv.core.runningAbi

internal fun recommendedTvVariant(abi: String?): String = when (abi) {
    "arm64-v8a", "armeabi-v7a" -> abi
    else -> "universal"
}

fun appVersionLine(context: Context): String =
    listOfNotNull(BuildConfig.VERSION_NAME.substringBefore('-'), "影院原生版", runningAbi(context)).joinToString(" · ")
