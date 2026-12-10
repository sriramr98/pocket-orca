import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:lifecycle_app/models/controller_models.dart';

/// Persists Controller Pairing credentials on the mobile device.
abstract class PairingStorage {
  Future<PairingCredentials?> read();
  Future<void> save(PairingCredentials credentials);
  Future<void> clear();
}

/// Stores Controller Pairing credentials in Keychain or Android Keystore.
class SecurePairingStorage implements PairingStorage {
  SecurePairingStorage({FlutterSecureStorage? storage})
      : _storage = storage ??
            const FlutterSecureStorage(
              iOptions: IOSOptions(
                accessibility: KeychainAccessibility.first_unlock,
              ),
            );

  static const _urlKey = 'controller_url';
  static const _tokenKey = 'controller_auth_token';

  final FlutterSecureStorage _storage;

  @override
  Future<PairingCredentials?> read() async {
    final rawUrl = await _storage.read(key: _urlKey);
    final rawToken = await _storage.read(key: _tokenKey);
    if (rawUrl == null ||
        rawUrl.trim().isEmpty ||
        rawToken == null ||
        rawToken.trim().isEmpty) {
      return null;
    }
    try {
      final controllerUrl = validateControllerUrl(rawUrl);
      return PairingCredentials(
        controllerUrl: controllerUrl,
        authToken: rawToken.trim(),
      );
    } on FormatException {
      return null;
    }
  }

  @override
  Future<void> save(PairingCredentials credentials) async {
    await _storage.write(
      key: _urlKey,
      value: credentials.controllerUrl.toString(),
    );
    await _storage.write(
      key: _tokenKey,
      value: credentials.authToken,
    );
  }

  @override
  Future<void> clear() async {
    await _storage.delete(key: _urlKey);
    await _storage.delete(key: _tokenKey);
  }
}
