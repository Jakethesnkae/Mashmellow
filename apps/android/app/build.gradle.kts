plugins { id("com.android.application") }

android {
    namespace = "app.mashmellow"
    compileSdk = 35
    defaultConfig {
        applicationId = "app.mashmellow"
        minSdk = 26
        targetSdk = 35
        versionCode = (System.getenv("VERSION_CODE") ?: "1").toInt()
        versionName = "0.1.0"
    }
    val key = System.getenv("KEYSTORE_FILE")
    if (key != null) {
        signingConfigs.create("release") {
            storeFile = file(key)
            storePassword = System.getenv("KEYSTORE_PASSWORD")
            keyAlias = "mashmellow"
            keyPassword = storePassword
        }
        buildTypes.getByName("release").signingConfig = signingConfigs.getByName("release")
    }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}

// built from ../../mobile with gomobile, see the README
dependencies { implementation(files("libs/mobile.aar")) }
