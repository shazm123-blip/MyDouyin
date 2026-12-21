# JNI entry points of libmydouyin_core.so are looked up by name.
-keep class dev.margbug.mydouyin.tv.core.CoreBridge { *; }

# Downloaded DEX plugins link against these exact class and method names.
-keep class com.github.catvod.** { *; }

# CoverImages is the only Coil loader and always sets IGNORE. Fold its EXIF guard
# so the unreachable branch does not leave a reference to the excluded library.
-assumenosideeffects interface coil3.decode.ExifOrientationStrategy {
    public boolean supports(java.lang.String,okio.BufferedSource) return false;
}

# The explicit TV sources replace Media3's reflective source and extractor registries.
-checkdiscard class androidx.media3.exoplayer.source.DefaultMediaSourceFactory
-checkdiscard class androidx.media3.extractor.DefaultExtractorsFactory

# Strip verbose/debug/info logging calls in release builds.
-assumenosideeffects class android.util.Log {
    public static int v(...);
    public static int d(...);
    public static int i(...);
}
