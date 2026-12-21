import java.util.Properties

plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.plugin.compose")
    id("org.jetbrains.kotlin.plugin.serialization")
}

// The release key stays outside the repository. keystore.properties (ignored)
// names storeFile, storePassword, keyAlias and keyPassword.
val localSigning = providers.gradleProperty("tvLocalSigning").orNull == "1"
val keystore = Properties().apply {
    val config = rootProject.file("keystore.properties")
    if (!localSigning && config.isFile) {
        config.inputStream().use { load(it) }
        for (field in listOf("storeFile", "storePassword", "keyAlias", "keyPassword")) {
            require(!getProperty(field).isNullOrBlank()) { "Missing $field in keystore.properties" }
        }
    }
}

// Pure Android TV build: Android 9+ (API 28+), two ARM variants and a universal APK, 0 WebView.
val tvAbis = listOf("arm64-v8a", "armeabi-v7a")

val splitTvApks = providers.gradleProperty("tvSplitApks").orNull == "1"

android {
    splits {
        abi {
            isEnable = splitTvApks
            reset()
            include(*tvAbis.toTypedArray())
            isUniversalApk = true
        }
    }
    namespace = "dev.margbug.mydouyin.tv"
    // AndroidX dependencies require a newer compile SDK than targetSdk 35.
    compileSdk {
        version = release(37) { minorApiLevel = 2 }
    }

    defaultConfig {
        applicationId = "dev.margbug.mydouyin.tv"
        minSdk = 28
        targetSdk = 35
        if (!splitTvApks) ndk { abiFilters.addAll(tvAbis) }
        // Always use the mobile release track, including direct Gradle builds.
        val version = providers.gradleProperty("tvVersion").orNull
            ?: rootProject.file("../../mobile-version.txt").readText().trim()
        val (major, minor, patch) = Regex("""(\d+)\.(\d+)\.(\d+)""").matchEntire(version)?.destructured
            ?: error("invalid TV version: $version")
        versionCode = major.toInt() * 10000 + minor.toInt() * 100 + patch.toInt()
        versionName = "$major.$minor.$patch-tv"
    }

    signingConfigs {
        if (keystore.isNotEmpty()) {
            create("release") {
                storeFile = rootProject.file(keystore.getProperty("storeFile"))
                storePassword = keystore.getProperty("storePassword")
                keyAlias = keystore.getProperty("keyAlias")
                keyPassword = keystore.getProperty("keyPassword")
            }
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            // Media3 1.11.1 keeps the reflective DefaultMediaSourceFactory constructors.
            // TV builds every source directly and uses no extension decoders, downloads
            // or video effects. Recheck those reflection rules when changing Media3.
            optimization {
                keepRules { ignoreFrom("androidx.media3:media3-exoplayer") }
            }
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
            signingConfig = if (localSigning) {
                signingConfigs.getByName("debug")
            } else {
                signingConfigs.findByName("release")
            }
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    buildFeatures {
        compose = true
        buildConfig = true
    }

    androidResources {
        localeFilters += listOf("zh", "zh-rCN", "en")
    }

    packaging {
        // Sideloaded TV APKs ship directly without Play App Bundles: Deflate-compressing both the
        // 16 KB-aligned Go core and classes.dex keeps split/universal APKs compact on Android 9+.
        jniLibs.useLegacyPackaging = true
        dex.useLegacyPackaging = true
        // The universal split also receives transitive libraries outside the ABI list.
        jniLibs.excludes += setOf("**/x86/*.so", "**/x86_64/*.so")
        resources.excludes += setOf(
            "DebugProbesKt.bin",
            "META-INF/*.version",
            "META-INF/LICENSE*",
            "META-INF/**/LICENSE*",
            "META-INF/NOTICE*",
            "META-INF/**/NOTICE*",
            "META-INF/*.kotlin_module",
            "kotlin/*.kotlin_builtins",
            "kotlin/**/*.kotlin_builtins",
            "okhttp3/internal/publicsuffix/**",
        )
    }

    testOptions {
        unitTests.isIncludeAndroidResources = true
        unitTests.isReturnDefaultValues = true
    }
}

// ContractJsonTest reads the Go fixture outside the Android project.
tasks.withType<Test>().configureEach {
    inputs.file(rootProject.file("../../internal/core/testdata/contract_fixtures.json"))
        .withPathSensitivity(PathSensitivity.RELATIVE)
}

// A direct Gradle build must not silently produce a single-ABI APK.
val verifyTvCores by tasks.registering {
    val libraries = tvAbis.map { file("src/main/jniLibs/$it/libmydouyin_core.so") }
    inputs.files(libraries)
    doLast {
        libraries.forEach {
            check(it.isFile && it.length() > 0) { "Missing $it. Run scripts/build-android-tv-core.sh" }
        }
    }
}
tasks.matching { it.name == "mergeDebugNativeLibs" || it.name == "mergeReleaseNativeLibs" }
    .configureEach { dependsOn(verifyTvCores) }

// All image requests use CoverImages with EXIF disabled. Media3 only renders audio/video.
configurations.implementation {
    exclude(group = "androidx.exifinterface", module = "exifinterface")
}

dependencies {
    val composeBom = "2026.09.00"
    val tvMaterial = "1.1.0"
    val activity = "1.13.0"
    val lifecycle = "2.10.0"
    val media3 = "1.11.1"
    val coil = "3.6.3"

    implementation(platform("androidx.compose:compose-bom:$composeBom"))
    implementation("androidx.compose.ui:ui")
    implementation("androidx.compose.foundation:foundation")
    implementation("androidx.tv:tv-material:$tvMaterial")
    implementation("androidx.activity:activity-compose:$activity")
    // Keep the original Lifecycle version for lifecycleScope and AndroidViewModel.
    implementation("androidx.lifecycle:lifecycle-runtime:$lifecycle")
    implementation("androidx.lifecycle:lifecycle-viewmodel:$lifecycle")

    implementation("androidx.media3:media3-exoplayer:$media3")
    implementation("androidx.media3:media3-exoplayer-hls:$media3")
    implementation("androidx.media3:media3-exoplayer-dash:$media3")
    implementation("androidx.media3:media3-datasource-okhttp:$media3")

    implementation("com.squareup.okhttp3:okhttp:4.12.0")
    implementation("org.jetbrains.kotlinx:kotlinx-serialization-json:1.13.0")
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.10.2")
    implementation("io.coil-kt.coil3:coil-compose-core:$coil")
    implementation("io.coil-kt.coil3:coil-network-okhttp:$coil")
    implementation("com.google.zxing:core:3.5.4")

    testImplementation("junit:junit:4.13.2")
    testImplementation("com.squareup.okhttp3:mockwebserver:4.12.0")
    testImplementation("com.squareup.okhttp3:okhttp-tls:4.12.0")
    testImplementation("org.jetbrains.kotlinx:kotlinx-coroutines-test:1.10.2")
    testImplementation(platform("androidx.compose:compose-bom:$composeBom"))
    testImplementation("androidx.compose.ui:ui-test-junit4")
    debugImplementation("androidx.compose.ui:ui-test-manifest")
    testImplementation("org.robolectric:robolectric:4.14.1")
}
