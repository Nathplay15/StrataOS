import java.util.Properties

plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.kotlin.compose)
    alias(libs.plugins.kotlin.serialization)
}

// The app has its own version (android/VERSION), independent of the NAS one:
// versionCode = major * 1 000 000 + minor * 1 000 + patch (0.7.0 → 7000).
// -PstrataVersion=0.10.2 overrides it (testing the app updates with a "newer" debug build).
val strataVersion = (findProperty("strataVersion") as String?) ?: rootDir.resolve("VERSION").readText().trim()
val strataVersionCode = strataVersion.split(".").map { it.takeWhile(Char::isDigit).toIntOrNull() ?: 0 }
    .let { (it.getOrElse(0) { 0 } * 1_000_000) + (it.getOrElse(1) { 0 } * 1_000) + it.getOrElse(2) { 0 } }

// Release signing: environment variables (CI) or android/keystore/keystore.properties
// (local, never committed). Without them the release build stays unsigned.
val keystoreProps = Properties().apply {
    val f = rootDir.resolve("keystore/keystore.properties")
    if (f.exists()) f.inputStream().use { load(it) }
}
fun signingValue(env: String, prop: String): String? = System.getenv(env)?.takeIf { it.isNotEmpty() } ?: keystoreProps.getProperty(prop)
val keystorePath = signingValue("STRATA_KEYSTORE", "storeFile")

// The user guide of the web interface (docs/GUIDE*.md), read by the Help screen.
val copyGuide by tasks.registering(Copy::class) {
    from(rootProject.file("../docs")) { include("GUIDE.md", "GUIDE.fr.md") }
    into(layout.buildDirectory.dir("generated/guide/guide"))
}
tasks.named("preBuild") { dependsOn(copyGuide) }

android {
    namespace = "io.github.nathplay15.strataos"
    // Compose 1.13 (BOM 2026.11) needs compileSdk 37.1 or later.
    compileSdk {
        version = release(37) { minorApiLevel = 2 }
    }

    sourceSets["main"].assets.srcDir(layout.buildDirectory.dir("generated/guide").get().asFile)

    defaultConfig {
        applicationId = "io.github.nathplay15.strataos"
        minSdk = 26
        targetSdk = 37
        versionCode = strataVersionCode
        versionName = strataVersion
    }

    signingConfigs {
        if (keystorePath != null) {
            create("release") {
                storeFile = file(keystorePath)
                storePassword = signingValue("STRATA_KEYSTORE_PASSWORD", "storePassword")
                keyAlias = signingValue("STRATA_KEY_ALIAS", "keyAlias")
                keyPassword = signingValue("STRATA_KEY_PASSWORD", "keyPassword")
            }
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
            if (keystorePath != null) signingConfig = signingConfigs.getByName("release")
        }
    }

    buildFeatures {
        compose = true
        buildConfig = true
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    // No Google Play dependency info block in the APK (F-Droid style builds).
    dependenciesInfo {
        includeInApk = false
        includeInBundle = false
    }

    testOptions {
        unitTests.isReturnDefaultValues = true
    }

    packaging {
        resources.excludes += setOf("META-INF/{AL2.0,LGPL2.1}", "META-INF/versions/9/OSGI-INF/MANIFEST.MF")
    }
}

dependencies {
    implementation(libs.androidx.core)
    implementation(libs.androidx.activity.compose)
    implementation(libs.androidx.fragment)
    implementation(libs.androidx.lifecycle.runtime)
    implementation(libs.androidx.lifecycle.viewmodel)
    implementation(libs.androidx.work)
    implementation(libs.androidx.biometric)
    implementation(platform(libs.compose.bom))
    implementation(libs.compose.ui)
    implementation(libs.compose.material3)
    implementation(libs.compose.icons)
    implementation(libs.compose.tooling.preview)
    implementation(libs.okhttp)
    implementation(libs.serialization.json)
    implementation(libs.coroutines.android)
    implementation(libs.zxing.embedded)
    implementation(libs.unifiedpush)
    // Video and music playback (Android app v2)
    implementation(libs.media3.exoplayer)
    implementation(libs.media3.ui)
    implementation(libs.media3.session)
    implementation(libs.media3.okhttp)

    testImplementation(libs.junit)
    testImplementation(libs.coroutines.test)
    testImplementation(libs.okhttp.mockwebserver)
}
