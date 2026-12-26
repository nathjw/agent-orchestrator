plugins {
    id("com.android.application") version "8.11.1"
    id("org.jetbrains.kotlin.android") version "2.2.21"
}

android {
    namespace = "io.aoagents.android"
    compileSdk = 36
    testBuildType = "fixture"
    buildToolsVersion = "35.0.0"
    defaultConfig {
        applicationId = "io.aoagents.android"
        minSdk = 28
        targetSdk = 36
        testInstrumentationRunner = "androidx.test.runner.AndroidJUnitRunner"
        versionCode = 1
        versionName = "0.1.0"
        resValue("string", "app_name", "Agent Orchestrator")
    }
    buildTypes {
        debug {
            applicationIdSuffix = ".debug"
            versionNameSuffix = "-debug"
            resValue("string", "app_name", "AO Debug")
        }
        create("fixture") {
            initWith(getByName("debug"))
            matchingFallbacks += "debug"
            applicationIdSuffix = ".fixture"
            resValue("string", "app_name", "AO Fixture")
        }
    }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
    buildFeatures { buildConfig = true }
}

kotlin { jvmToolchain(17) }

dependencies {
    implementation("androidx.window:window:1.3.0")
    implementation("androidx.window:window-java:1.3.0")
    implementation("androidx.core:core:1.16.0")
    implementation("androidx.webkit:webkit:1.14.0")
    implementation("com.squareup.moshi:moshi:1.15.2")
    implementation("com.squareup.okhttp3:okhttp:4.12.0")
    testImplementation("junit:junit:4.13.2")
    testImplementation("com.squareup.okhttp3:mockwebserver:4.12.0")
    androidTestImplementation("androidx.test:runner:1.6.2")
    androidTestImplementation("androidx.test.uiautomator:uiautomator:2.3.0")
}

// Always rebuild from source, even when only a shared token or component changed.
// Sync removes obsolete Vite hashes before Android merges the generated assets.
val workspace = rootDir.parentFile
val bundleMobile by tasks.registering(Exec::class) {
    workingDir(workspace)
    val npm = if (System.getProperty("os.name").startsWith("Windows")) "npm.cmd" else "npm"
    commandLine(npm, "--prefix", "mobile", "run", "build")
}
val mobileAssets by tasks.registering(Sync::class) {
    dependsOn(bundleMobile)
    from(workspace.resolve("mobile/dist"))
    into(layout.buildDirectory.dir("generated/mobileAssets"))
}
val brandResources by tasks.registering(Sync::class) {
    from(workspace.resolve("frontend/assets/icon.png"))
    into(layout.buildDirectory.dir("generated/brand/drawable-nodpi"))
}
android.sourceSets["main"].apply {
    assets.srcDir(layout.buildDirectory.dir("generated/mobileAssets"))
    res.srcDir(layout.buildDirectory.dir("generated/brand"))
}
tasks.named("preBuild") { dependsOn(mobileAssets, brandResources) }

// Only the disposable fixture APK overrides the production entry. Keep the
// alternate assets outside mobile/dist, including after incremental builds.
val fixtureAssets by tasks.registering(Exec::class) {
    workingDir(workspace)
    val npm = if (System.getProperty("os.name").startsWith("Windows")) "npm.cmd" else "npm"
    commandLine(npm, "--prefix", "mobile", "run", "build", "--", "--mode", "fixture", "--outDir", ".cache/fixture")
}
android.sourceSets["fixture"].assets.srcDir(workspace.resolve("mobile/.cache/fixture"))
tasks.matching { it.name == "mergeFixtureAssets" }.configureEach { dependsOn(fixtureAssets) }
