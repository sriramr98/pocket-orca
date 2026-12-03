# Flutter Mobile Distribution and Device Capabilities for the Lifecycle App

This document records how to build, install, and run the **Lifecycle App** on a personal iOS or Android phone, and lists the Flutter packages and platform settings the **Lifecycle App** needs for **Controller Pairing** and **Orca Pairing**.

## 1. Physical iOS Device Provisioning

Apple requires macOS and Xcode to build and sign iOS apps ([Flutter iOS deployment docs](https://docs.flutter.dev/deployment/ios)). You choose between two official Apple signing tracks: a free Apple Account (Personal Team in Xcode) or a paid Apple Developer Program membership.

| Track | Annual Cost | Profile or Build Expiration | Device and App Limits | TestFlight Support | Entitlements |
| --- | --- | --- | --- | --- | --- |
| Free Apple Account (Personal Team) | $0 ([About Your Developer Account](https://developer.apple.com/help/account/basics/about-your-developer-account/)) | 7 days from issuance ([About Your Developer Account](https://developer.apple.com/help/account/basics/about-your-developer-account/)) | Up to 3 devices, 3 apps per device, and 10 App IDs per 7 days ([About Your Developer Account](https://developer.apple.com/help/account/basics/about-your-developer-account/)) | No ([About Your Developer Account](https://developer.apple.com/help/account/basics/about-your-developer-account/)) | Basic capabilities only; excludes App Store Connect services ([About Your Developer Account](https://developer.apple.com/help/account/basics/about-your-developer-account/)) |
| Paid Apple Developer Program — Ad Hoc or Development | $99 USD per membership year ([What's Included](https://developer.apple.com/programs/whats-included/)) | Tied to your active membership and certificate; requires renewal when expired ([Edit, download, or delete profiles](https://developer.apple.com/help/account/provisioning-profiles/edit-download-or-delete-profiles/)) | Up to 100 devices per product family per membership year ([Devices Overview](https://developer.apple.com/help/account/devices/devices-overview/)) | Optional on same membership | Full Apple capabilities ([What's Included](https://developer.apple.com/programs/whats-included/)) |
| Paid Apple Developer Program — TestFlight | $99 USD per membership year ([What's Included](https://developer.apple.com/programs/whats-included/)) | 90 days per uploaded build ([TestFlight Overview](https://developer.apple.com/help/app-store-connect/test-a-beta-version/testflight-overview/)) | Up to 100 internal users and 10,000 external testers; no per-device UDID limit ([TestFlight Overview](https://developer.apple.com/help/app-store-connect/test-a-beta-version/testflight-overview/)) | Yes ([TestFlight Overview](https://developer.apple.com/help/app-store-connect/test-a-beta-version/testflight-overview/)) | Full Apple capabilities ([What's Included](https://developer.apple.com/programs/whats-included/)) |

### Free Apple Account (Xcode Personal Team)

1. Sign in to Xcode with a free Apple Account to create a Personal Team ([About Your Developer Account](https://developer.apple.com/help/account/basics/about-your-developer-account/)).
2. Enable **Developer Mode** in iOS Settings under **Privacy & Security** after you connect the phone to Xcode ([Enabling Developer Mode on a device](https://developer.apple.com/documentation/xcode/enabling-developer-mode-on-a-device)).
3. Connect the phone to macOS and run the build from Xcode or Flutter (`flutter run --release`).
4. Apple sets strict limits on a Personal Team ([About Your Developer Account](https://developer.apple.com/help/account/basics/about-your-developer-account/)):
   - Provisioning profiles expire 7 days after issuance. After 7 days, the **Lifecycle App** stops opening on the phone, so you must reconnect the phone to macOS and rebuild and reinstall it.
   - You can register up to 3 devices (expiring after 7 days), install up to 3 apps per device, and register up to 10 App IDs (expiring after 7 days).
   - You cannot upload builds to TestFlight or App Store Connect ([About Your Developer Account](https://developer.apple.com/help/account/basics/about-your-developer-account/)).
5. Third-party re-signing tools such as AltStore Classic do not remove Apple's free-account limits. When you sign with a free Apple Account, AltStore still enforces the 7-day expiration and the 3-app-per-device limit, and requires a computer running AltServer on the same network to re-sign the app every 7 days ([AltStore FAQ](https://faq.altstore.io/altstore-classic/your-altstore)).

### Paid Apple Developer Program ($99 USD per year)

1. Enroll in the Apple Developer Program for $99 USD per membership year ([What's Included](https://developer.apple.com/programs/whats-included/)).
2. Choose **Ad Hoc distribution** or **TestFlight**:
   - **Ad Hoc distribution**: Register your phone's UDID in Apple Developer (up to 100 devices per product family per membership year) ([Devices Overview](https://developer.apple.com/help/account/devices/devices-overview/)). Create an Ad Hoc provisioning profile ([Create an ad hoc provisioning profile](https://developer.apple.com/help/account/provisioning-profiles/create-an-ad-hoc-provisioning-profile/)) and build an `.ipa` file with `flutter build ipa --export-method ad-hoc` ([Flutter iOS deployment docs](https://docs.flutter.dev/deployment/ios)). Note that for iOS development-signed and ad-hoc-signed apps, Apple provides an optional 7-day offline provisioning profile if the phone launches without network access ([Provisioning profile updates](https://developer.apple.com/help/account/provisioning-profiles/provisioning-profile-updates/)). When a provisioning profile expires, you regenerate it and reinstall the **Lifecycle App** ([Edit, download, or delete profiles](https://developer.apple.com/help/account/provisioning-profiles/edit-download-or-delete-profiles/)).
   - **TestFlight**: Register a Bundle ID and create an app record in App Store Connect ([Flutter iOS deployment docs](https://docs.flutter.dev/deployment/ios)). Run `flutter build ipa` and upload the `.ipa` file to App Store Connect ([Flutter iOS deployment docs](https://docs.flutter.dev/deployment/ios)). Install the **Lifecycle App** through the TestFlight app on your phone ([TestFlight Overview](https://developer.apple.com/help/app-store-connect/test-a-beta-version/testflight-overview/)). Each TestFlight build expires 90 days after upload, so you must upload a new build with a higher build number every 90 days ([TestFlight Overview](https://developer.apple.com/help/app-store-connect/test-a-beta-version/testflight-overview/)). Internal testers (up to 100 App Store Connect users) receive builds without Beta App Review, while external testing (up to 10,000 users) requires review ([TestFlight Overview](https://developer.apple.com/help/app-store-connect/test-a-beta-version/testflight-overview/)).

## 2. Android Distribution via Direct Release APK

Android lets you build a signed release APK and install it directly on a personal Android phone without a Google Play Console account or Google Play's $25 USD one-time registration fee ([Alternative distribution](https://developer.android.com/distribute/marketing-tools/alternative-distribution), [Play Console registration](https://support.google.com/googleplay/android-developer/answer/6112435?hl=en)).

### Build and Install Steps

1. Generate a signing keystore with `keytool` and reference it from `android/key.properties` and `android/app/build.gradle` ([Flutter Android deployment docs](https://docs.flutter.dev/deployment/android)). Keep this keystore file so future updates use the same signing key.
2. Build a release APK ([Flutter Android deployment docs](https://docs.flutter.dev/deployment/android)):
   - Run `flutter build apk` to create one universal APK at `build/app/outputs/flutter-apk/app-release.apk`.
   - Or run `flutter build apk --split-per-abi` to create smaller architecture-specific APKs (`armeabi-v7a`, `arm64-v8a`, `x86_64`).
3. Install the APK on your phone ([Flutter Android deployment docs](https://docs.flutter.dev/deployment/android), [Alternative distribution](https://developer.android.com/distribute/marketing-tools/alternative-distribution)):
   - **Over USB**: Connect the phone with USB debugging enabled and run `flutter install` from the project directory.
   - **Directly on the phone**: Transfer `app-release.apk` to the phone and open it. Android prompts you to grant the **Install unknown apps** permission for the browser or file manager that opens the APK ([Alternative distribution](https://developer.android.com/distribute/marketing-tools/alternative-distribution)).
4. **Persistence**: A release APK signed with your own keystore has no 7-day or 90-day expiration on the phone. It stays installed and runs indefinitely.

## 3. Required Flutter Packages and Device Capabilities

The **Lifecycle App** needs three capabilities: secure local storage for the **Controller Pairing** session token, camera QR scanning for **Controller Pairing**, and custom-scheme URL launching for **Orca Pairing** (`orca://pair?code=...`).

### Summary of Official Package Versions

| Capability | Package | Verified Version (pub.dev) | Minimum Flutter / Dart SDK | Minimum Platform OS |
| --- | --- | --- | --- | --- |
| Session token storage | [`flutter_secure_storage`](https://pub.dev/packages/flutter_secure_storage) | `11.2.0` | Flutter `>=3.19.0`, Dart `>=3.8.0 <4.0.0` | Android API 23+ (6.0) ([`flutter_secure_storage` on pub.dev](https://pub.dev/packages/flutter_secure_storage)) |
| QR code scanning | [`mobile_scanner`](https://pub.dev/packages/mobile_scanner) | `7.5.0` | Flutter `>=3.29.0`, Dart `^3.7.0` | Android (CameraX / ML Kit), iOS (AVFoundation / Apple Vision) ([`mobile_scanner` on pub.dev](https://pub.dev/packages/mobile_scanner)) |
| `orca://` deep link launch | [`url_launcher`](https://pub.dev/packages/url_launcher) | `6.3.3` | Flutter `>=3.41.0`, Dart `^3.11.0` | Android SDK 24+, iOS 13.0+ ([`url_launcher` on pub.dev](https://pub.dev/packages/url_launcher)) |

### 3.1 Secure Storage for the Controller Pairing Session Token (`flutter_secure_storage`)

- **iOS behavior**: `flutter_secure_storage` stores key-value pairs in Apple **Keychain Services** ([Keychain Services](https://developer.apple.com/documentation/security/keychain-services), [`flutter_secure_storage` on pub.dev](https://pub.dev/packages/flutter_secure_storage)). Set `IOSOptions(accessibility: KeychainAccessibility.first_unlock)` or `unlocked` (default) to control when iOS allows reads ([`flutter_secure_storage` on pub.dev](https://pub.dev/packages/flutter_secure_storage)).
- **Android behavior and `EncryptedSharedPreferences` deprecation**:
  - Google deprecated `EncryptedSharedPreferences` in Jetpack Security ([`EncryptedSharedPreferences` reference](https://developer.android.com/reference/androidx/security/crypto/EncryptedSharedPreferences)).
  - Starting in `flutter_secure_storage` `10.0.0`, the plugin stopped recommending Jetpack `EncryptedSharedPreferences`, raised the minimum Android SDK to API 23 (Android 6.0+), and switched its default `AndroidOptions()` to custom ciphers backed by the **Android Keystore system** (`RSA/ECB/OAEPWithSHA-256AndMGF1Padding` for key wrapping and `AES/GCM/NoPadding` for data encryption) ([`flutter_secure_storage` on pub.dev](https://pub.dev/packages/flutter_secure_storage), [Android Keystore system](https://developer.android.com/privacy-and-security/keystore)).
  - The Android Keystore keeps cryptographic key material outside the app process, backed by a Trusted Execution Environment (TEE) or StrongBox Secure Element on supported hardware ([Android Keystore system](https://developer.android.com/privacy-and-security/keystore)).
  - `flutter_secure_storage` also offers `AndroidOptions.biometric(enforceBiometrics: ...)` on API 23+ (and API 28+ when `enforceBiometrics: true`), which requires `<uses-permission android:name="android.permission.USE_BIOMETRIC"/>` in `AndroidManifest.xml` ([`flutter_secure_storage` on pub.dev](https://pub.dev/packages/flutter_secure_storage)).
- **Required Android backup setting**: Disable Android Auto Backup (`android:allowBackup="false"` in `android/app/src/main/AndroidManifest.xml`) or exclude the plugin's `SharedPreferences` files from backup rules. Otherwise, restoring backed-up ciphertext onto another device with a different Android Keystore throws `java.security.InvalidKeyException: Failed to unwrap key` ([`flutter_secure_storage` on pub.dev](https://pub.dev/packages/flutter_secure_storage)).

### 3.2 Scanning the Controller Pairing QR Code (`mobile_scanner`)

- **Platform backends**: `mobile_scanner` uses CameraX and Google ML Kit on Android, and AVFoundation and Apple Vision on iOS ([`mobile_scanner` on pub.dev](https://pub.dev/packages/mobile_scanner)).
- **iOS configuration (`ios/Runner/Info.plist`)**: You must add `NSCameraUsageDescription` so iOS permits camera access; omitting it crashes the app when it requests the camera ([`NSCameraUsageDescription`](https://developer.apple.com/documentation/bundleresources/information-property-list/nscamerausagedescription), [`mobile_scanner` on pub.dev](https://pub.dev/packages/mobile_scanner)). Add `NSPhotoLibraryUsageDescription` only if you also let users pick a QR image from Photos ([`mobile_scanner` on pub.dev](https://pub.dev/packages/mobile_scanner)).

```xml
<key>NSCameraUsageDescription</key>
<string>The Lifecycle App needs camera access to scan Controller Pairing QR codes.</string>
```

- **Android configuration**: `mobile_scanner` merges the Android camera permission automatically and requests runtime camera permission when the scanner starts ([`mobile_scanner` on pub.dev](https://pub.dev/packages/mobile_scanner)).
  - **Bundled vs. unbundled ML Kit**: By default, `mobile_scanner` bundles ML Kit barcode scanning inside the APK so scanning works offline immediately, adding 3 MB to 10 MB to the APK size ([`mobile_scanner` on pub.dev](https://pub.dev/packages/mobile_scanner)). To reduce APK size to about 600 KB and download the model through Google Play Services on first use, set `dev.steenbakker.mobile_scanner.useUnbundled=true` in `android/gradle.properties` ([`mobile_scanner` on pub.dev](https://pub.dev/packages/mobile_scanner)). For a sideloaded APK on a phone without Google Play Services, keep the default bundled mode.

### 3.3 Launching the Orca Pairing Deep Link (`url_launcher`)

When the **Lifecycle App** hands off to an **Orca Client** on the phone by opening `orca://pair?code=...`, `url_launcher` calls the host operating system to open that URL ([`url_launcher` on pub.dev](https://pub.dev/packages/url_launcher)). Both iOS and Android block queries for custom URL schemes unless you declare them in advance:

- **iOS (`ios/Runner/Info.plist`)**: Add `orca` to `LSApplicationQueriesSchemes` so `canLaunchUrl` can detect whether an **Orca Client** is installed before launching ([`UIApplication.canOpenURL(_:)`](https://developer.apple.com/documentation/uikit/uiapplication/canopenurl(_:)), [`url_launcher` on pub.dev](https://pub.dev/packages/url_launcher)).

```xml
<key>LSApplicationQueriesSchemes</key>
<array>
  <string>orca</string>
</array>
```

- **Android (`android/app/src/main/AndroidManifest.xml`)**: Starting with Android 11 (API level 30), Android restricts package visibility ([Declaring package visibility needs](https://developer.android.com/training/package-visibility/declaring)). Add a `<queries>` block as a direct child of `<manifest>` so `canLaunchUrl` and `launchUrl` can resolve the `orca` scheme ([`url_launcher` on pub.dev](https://pub.dev/packages/url_launcher), [Declaring package visibility needs](https://developer.android.com/training/package-visibility/declaring)).

```xml
<manifest xmlns:android="http://schemas.android.com/apk/res/android">
  <queries>
    <intent>
      <action android:name="android.intent.action.VIEW" />
      <data android:scheme="orca" />
    </intent>
  </queries>
  <application ...>
    ...
  </application>
</manifest>
```

## 4. Practical Trade-offs for a Personal Phone

- **Android (sideloaded release APK)**: Best option for personal, zero-cost, long-lived use. Build once with `flutter build apk` (or `--split-per-abi`), sign with your own keystore, and install via USB or on-device file manager. The app has no expiration date and no Google Play fee.
- **iOS without paying $99/year**: Works for trying the **Lifecycle App**, but you must reconnect your iPhone to macOS and rebuild every 7 days because Personal Team profiles expire in 7 days ([About Your Developer Account](https://developer.apple.com/help/account/basics/about-your-developer-account/)).
- **iOS with the $99/year Apple Developer Program**: Removes the 7-day friction. Use **TestFlight** if you prefer over-the-air updates (requires uploading a new build every 90 days) ([TestFlight Overview](https://developer.apple.com/help/app-store-connect/test-a-beta-version/testflight-overview/)), or **Ad Hoc** if you prefer direct installation on registered devices without App Store Connect uploads ([Create an ad hoc provisioning profile](https://developer.apple.com/help/account/provisioning-profiles/create-an-ad-hoc-provisioning-profile/)).
