import java.io.File
import java.util.Properties

plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.kotlin.compose)
}

val releaseSigningProps = Properties().apply {
    val propPath = System.getenv("CLOVA_SIGNING_PROPERTIES")?.trim().orEmpty()
    if (propPath.isNotEmpty()) {
        val f = File(propPath)
        if (f.isFile) {
            f.inputStream().use { load(it) }
        }
    }
}

fun signingValue(envKey: String, propKey: String): String =
    System.getenv(envKey)?.trim().orEmpty().ifEmpty {
        releaseSigningProps.getProperty(propKey)?.trim().orEmpty()
    }

val releaseStoreFilePath = signingValue("CLOVA_RELEASE_STORE_FILE", "storeFile")
val releaseStorePassword = signingValue("CLOVA_RELEASE_STORE_PASSWORD", "storePassword")
val releaseKeyAlias = signingValue("CLOVA_RELEASE_KEY_ALIAS", "keyAlias")
val releaseKeyPassword = signingValue("CLOVA_RELEASE_KEY_PASSWORD", "keyPassword")
val hasReleaseSigning = releaseStoreFilePath.isNotEmpty() &&
    File(releaseStoreFilePath).isFile &&
    releaseStorePassword.isNotEmpty() &&
    releaseKeyAlias.isNotEmpty() &&
    releaseKeyPassword.isNotEmpty()

android {
    namespace = "com.clovagenius.app"
    compileSdk = 35

    defaultConfig {
        applicationId = "com.clovagenius.app"
        minSdk = 24
        targetSdk = 35
        versionCode = 6
        versionName = "1.5.1-public"
    }

    signingConfigs {
        if (hasReleaseSigning) {
            create("release") {
                storeFile = File(releaseStoreFilePath)
                storePassword = releaseStorePassword
                keyAlias = releaseKeyAlias
                keyPassword = releaseKeyPassword
                enableV1Signing = true
                enableV2Signing = true
            }
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = false
            isDebuggable = false
            if (hasReleaseSigning) {
                signingConfig = signingConfigs.getByName("release")
            }
        }
    }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_11
        targetCompatibility = JavaVersion.VERSION_11
    }
    buildFeatures {
        compose = true
    }
}

dependencies {
    implementation(platform(libs.androidx.compose.bom))
    implementation(libs.androidx.activity.compose)
    implementation(libs.androidx.compose.material3)
    implementation(libs.androidx.compose.ui)
    implementation(libs.androidx.compose.ui.graphics)
    implementation(libs.androidx.compose.ui.tooling.preview)
    implementation(libs.androidx.core.ktx)
    implementation(libs.androidx.lifecycle.runtime.ktx)
    testImplementation(libs.junit)
    debugImplementation(libs.androidx.compose.ui.tooling)
}
