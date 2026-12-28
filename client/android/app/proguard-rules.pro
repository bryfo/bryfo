# Preserve gomobile-generated JNI bridge classes and runtime hooks
-keep class mobilecore.** { *; }
-keep interface mobilecore.** { *; }
-keep class go.** { *; }
-keepclassmembers class dev.bryfo.mobile.engine.LocalEngineHost {
    public void onEvent(java.lang.String, java.lang.String);
    public void onLog(java.lang.String, java.lang.String);
}

# Preserve Flutter Activity, Application, and platform-channel entrypoints
-keep class dev.bryfo.mobile.BryfoApp { *; }
-keep class dev.bryfo.mobile.MainActivity { *; }
-keep class dev.bryfo.mobile.background.OtpCopyReceiver { *; }
-keep class dev.bryfo.mobile.background.MailSyncWorker { *; }
-keep class * extends androidx.work.ListenableWorker {
    public <init>(android.content.Context, androidx.work.WorkerParameters);
}

# Preserve Room / WorkManager / AndroidX Startup constructors instantiated via reflection under R8 Full Mode
-keep class * extends androidx.room.RoomDatabase {
    <init>();
}
-keep class androidx.work.impl.WorkDatabase_Impl { *; }
-keep class * implements androidx.startup.Initializer {
    <init>();
}

# Preserve Flutter embedding classes referenced via reflection
-keep class io.flutter.app.** { *; }
-keep class io.flutter.plugin.** { *; }
-keep class io.flutter.util.** { *; }
-keep class io.flutter.view.** { *; }
-keep class io.flutter.embedding.** { *; }

# Optional OkHttp & Flutter Play Core deferred-component references (Bryfo ships 100% FOSS without Play Core)
-dontwarn okhttp3.internal.platform.**
-dontwarn org.conscrypt.**
-dontwarn org.bouncycastle.**
-dontwarn org.openjsse.**
-dontwarn com.google.android.play.core.**
