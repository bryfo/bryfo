# Preserve gomobile-generated JNI bridge classes and runtime hooks
-keep class mobilecore.** { *; }
-keep interface mobilecore.** { *; }
-keep class go.** { *; }
-keepclassmembers class dev.bryfo.mobile.engine.LocalEngineHost {
    public void onEvent(java.lang.String, java.lang.String);
    public void onLog(java.lang.String, java.lang.String);
}

# Preserve WebView JavaScript bridge entrypoints
-keepattributes JavascriptInterface
-keepclassmembers class dev.bryfo.mobile.webview.BryfoJsBridge {
    @android.webkit.JavascriptInterface <methods>;
}
-keepclassmembers class * {
    @android.webkit.JavascriptInterface <methods>;
}

# Optional OkHttp platform references
-dontwarn okhttp3.internal.platform.**
-dontwarn org.conscrypt.**
-dontwarn org.bouncycastle.**
-dontwarn org.openjsse.**
