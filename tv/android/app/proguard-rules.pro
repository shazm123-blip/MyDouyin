# JNI entry points of libmydouyin_core.so are looked up by name.
-keep class dev.margbug.mydouyin.tv.core.CoreBridge { *; }

# Downloaded DEX plugins link against these exact class and method names.
-keep class com.github.catvod.** { *; }

# Strip verbose/debug/info logging calls in release builds.
-assumenosideeffects class android.util.Log {
    public static int v(...);
    public static int d(...);
    public static int i(...);
}
