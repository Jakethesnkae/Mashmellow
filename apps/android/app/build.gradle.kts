plugins { id("com.android.application") }

android {
    namespace = "app.mashmellow"
    compileSdk = 35
    defaultConfig {
        applicationId = "app.mashmellow"
        minSdk = 26
        targetSdk = 35
        versionCode = 1
        versionName = "0.1.0"
    }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}

// built from ../../mobile with gomobile, see the README
dependencies { implementation(files("libs/mobile.aar")) }
