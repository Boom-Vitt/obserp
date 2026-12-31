-keep class org.boombignose.bbnmobile.ObserpBridge {
    native <methods>;
}
-keepclassmembers class org.boombignose.bbnmobile.MainActivity$NativeHostInterface {
    @android.webkit.JavascriptInterface <methods>;
}
-keepattributes JavascriptInterface
