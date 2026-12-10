import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:lifecycle_app/models/controller_models.dart';
import 'package:lifecycle_app/services/pairing_storage.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('SecurePairingStorage', () {
    setUp(() {
      FlutterSecureStorage.setMockInitialValues(<String, String>{});
    });

    test('saves, reads, and clears Controller Pairing credentials', () async {
      final storage = SecurePairingStorage();

      expect(await storage.read(), isNull);

      final credentials = PairingCredentials(
        controllerUrl: Uri.parse('https://controller.fly.dev'),
        authToken: 'session-token-abc',
      );
      await storage.save(credentials);

      final loaded = await storage.read();
      expect(loaded, isNotNull);
      expect(loaded!.controllerUrl, Uri.parse('https://controller.fly.dev'));
      expect(loaded.authToken, 'session-token-abc');

      await storage.clear();
      expect(await storage.read(), isNull);
    });

    test('returns null when stored values are incomplete or invalid', () async {
      FlutterSecureStorage.setMockInitialValues(<String, String>{
        'controller_url': 'not a url',
        'controller_auth_token': 'token',
      });

      final storage = SecurePairingStorage();
      expect(await storage.read(), isNull);
    });
  });
}
