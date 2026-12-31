plugins {
    id("com.android.application")
    id("kotlin-android")
}

android {
    namespace = "org.boombignose.bbnmobile"
    compileSdk = 35

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    kotlinOptions {
        jvmTarget = JavaVersion.VERSION_17.toString()
    }

    defaultConfig {
        applicationId = "org.boombignose.bbnmobile.app"
        minSdk = 28
        targetSdk = 35
        versionCode = 234
        versionName = "2.4.1"
    }

    // Feeds the merged manifest and resources to unit tests, so ShellConfigTest pins what
    // ships (library manifests included) and reruns whenever either of them changes.
    testOptions.unitTests.isIncludeAndroidResources = true

    buildTypes {
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(
                getDefaultProguardFile("proguard-android-optimize.txt"),
                "proguard-rules.pro"
            )
        }
    }
}

dependencies {
    // FileProvider only: lends the camera app a content:// URI into the private cache.
    implementation("androidx.core:core:1.16.0") {
        // Its baseline-profile installer would merge an exported receiver and a startup
        // provider into the manifest; MainActivity stays the only exported component.
        exclude(group = "androidx.profileinstaller")
    }
    // ProxyController only: WebView traffic outside loopback, the org server and Meta OAuth is
    // sent to a dead proxy (MainActivity.lockWebViewEgress). Pinned; declared in sbom.cdx.json and NOTICE.
    implementation("androidx.webkit:webkit:1.15.0") {
        exclude(group = "androidx.profileinstaller")
    }
    testImplementation("junit:junit:4.13.2")
}

// sbom.cdx.json lists every third-party module the APK ships (release runtime classpath).
// `./gradlew :app:writeSbom` regenerates it; preBuild fails while it is stale, so nothing ships undeclared.
val sbomFile = file("sbom.cdx.json")
fun sbomJson(): String {
    val modules = configurations.getByName("releaseRuntimeClasspath").incoming.resolutionResult.allComponents
        .map { it.id }
        .filterIsInstance<org.gradle.api.artifacts.component.ModuleComponentIdentifier>()
        .sortedBy { "${it.group}:${it.module}" }
    val components = modules.map {
        val purl = "pkg:maven/${it.group}/${it.module}@${it.version}"
        mapOf("type" to "library", "bom-ref" to purl, "group" to it.group, "name" to it.module, "version" to it.version, "purl" to purl)
    }
    val doc = mapOf(
        "bomFormat" to "CycloneDX", "specVersion" to "1.5", "version" to 1,
        "metadata" to mapOf("component" to mapOf("type" to "application", "bom-ref" to "obserp-android-shell", "name" to "obserp-android-shell")),
        "components" to components,
    )
    return groovy.json.JsonOutput.prettyPrint(groovy.json.JsonOutput.toJson(doc)) + "\n"
}
tasks.register("writeSbom") { doLast { sbomFile.writeText(sbomJson()) } }
val verifySbom = tasks.register("verifySbom") {
    doLast {
        check(sbomFile.isFile && sbomFile.readText() == sbomJson()) {
            "app/sbom.cdx.json is stale: run ./gradlew :app:writeSbom and update the Android section of NOTICE"
        }
    }
}
tasks.named("preBuild") { dependsOn(verifySbom) }
