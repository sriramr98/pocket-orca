import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:lifecycle_app/main.dart';
import 'package:lifecycle_app/services/controller_client.dart';
import 'package:lifecycle_app/services/pairing_storage.dart';

class FakePairingStorage implements PairingStorage {
  FakePairingStorage([this._stored]);

  PairingCredentials? _stored;
  int clearCount = 0;

  @override
  Future<PairingCredentials?> read() async => _stored;

  @override
  Future<void> save(PairingCredentials credentials) async {
    _stored = credentials;
  }

  @override
  Future<void> clear() async {
    clearCount++;
    _stored = null;
  }
}

class FakePairingClient implements ControllerPairingClient {
  FakePairingClient(this._onPair);

  final Future<PairingCredentials> Function(Uri controllerUrl, String code)
      _onPair;
  final List<(Uri, String)> calls = <(Uri, String)>[];

  @override
  Future<PairingCredentials> pair({
    required Uri controllerUrl,
    required String pairingCode,
  }) {
    calls.add((controllerUrl, pairingCode));
    return _onPair(controllerUrl, pairingCode);
  }
}

class FakeStatusClient implements ControllerClient {
  FakeStatusClient(
    this._onFetch, {
    this.onWake,
    this.onStop,
    this.onListSnapshots,
    this.onCreateSnapshot,
    this.onReplaceHost,
    this.onConfirmDeleteReplaced,
  });

  final Future<HostStatus> Function() _onFetch;
  final Future<HostStatus> Function()? onWake;
  final Future<HostStatus> Function()? onStop;
  final Future<List<VolumeSnapshot>> Function()? onListSnapshots;
  final Future<VolumeSnapshot> Function()? onCreateSnapshot;
  final Future<HostReplacementResult> Function(String snapshotId)? onReplaceHost;
  final Future<void> Function()? onConfirmDeleteReplaced;

  @override
  Future<HostStatus> fetchStatus() => _onFetch();

  @override
  Future<HostStatus> wake() async =>
      onWake != null ? onWake!() : const HostStatus(state: OrcaHostState.starting);

  @override
  Future<HostStatus> stop() async =>
      onStop != null ? onStop!() : const HostStatus(state: OrcaHostState.stopping);

  @override
  Future<List<VolumeSnapshot>> listSnapshots() async =>
      onListSnapshots != null ? onListSnapshots!() : const <VolumeSnapshot>[];

  @override
  Future<VolumeSnapshot> createSnapshot() async =>
      onCreateSnapshot != null
          ? onCreateSnapshot!()
          : const VolumeSnapshot(id: 'vs_new', status: 'waiting');

  @override
  Future<HostReplacementResult> replaceHost(String snapshotId) async =>
      onReplaceHost != null
          ? onReplaceHost!(snapshotId)
          : const HostReplacementResult(hostId: 'mach-2', volumeId: 'vol-2');

  @override
  Future<void> confirmDeleteReplaced() async {
    if (onConfirmDeleteReplaced != null) {
      await onConfirmDeleteReplaced!();
    }
  }

  @override
  Future<RelayStatus> fetchRelayStatus() async =>
      const RelayStatus(signedIn: true);

  @override
  Future<MobilePairingOffer> createMobilePairing() async =>
      const MobilePairingOffer(pairingUrl: 'orca://pair?code=mobile-test');
}

void main() {
  testWidgets('routes straight to status screen when credentials are stored',
      (tester) async {
    final storage = FakePairingStorage(
      PairingCredentials(
        controllerUrl: Uri.parse('https://ctrl.fly.dev'),
        authToken: 'saved-token',
      ),
    );
    final pairingClient = FakePairingClient(
      (_, _) => throw UnimplementedError('should not pair'),
    );

    PairingCredentials? builtFor;
    await tester.pumpWidget(
      LifecycleApp(
        storage: storage,
        pairingClient: pairingClient,
        clientBuilder: (creds) {
          builtFor = creds;
          return FakeStatusClient(
            () async => const HostStatus(
              state: OrcaHostState.started,
              hostId: 'mach-1',
            ),
          );
        },
      ),
    );
    await tester.pumpAndSettle();

    expect(builtFor?.authToken, 'saved-token');
    expect(find.text('Orca Host Status'), findsOneWidget);
    expect(find.text('Started'), findsOneWidget);
    expect(find.widgetWithText(AppBar, 'Controller Pairing'), findsNothing);
  });

  testWidgets('manual Controller Pairing persists credentials and opens status',
      (tester) async {
    final storage = FakePairingStorage();
    final pairingClient = FakePairingClient((url, code) async {
      return PairingCredentials(
        controllerUrl: url,
        authToken: 'issued-token-$code',
      );
    });

    await tester.pumpWidget(
      LifecycleApp(
        storage: storage,
        pairingClient: pairingClient,
        clientBuilder: (creds) => FakeStatusClient(
          () async => const HostStatus(
            state: OrcaHostState.stopped,
            hostId: 'mach-2',
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.widgetWithText(AppBar, 'Controller Pairing'), findsOneWidget);

    await tester.enterText(
      find.widgetWithText(TextFormField, 'Lifecycle Controller URL'),
      'https://ctrl.fly.dev',
    );
    await tester.enterText(
      find.widgetWithText(TextFormField, 'Controller Pairing Code'),
      'manual-secret',
    );
    await tester.tap(find.widgetWithText(FilledButton, 'Controller Pairing'));
    await tester.pumpAndSettle();

    expect(pairingClient.calls, hasLength(1));
    expect(pairingClient.calls.first.$1, Uri.parse('https://ctrl.fly.dev'));
    expect(pairingClient.calls.first.$2, 'manual-secret');

    final saved = await storage.read();
    expect(saved?.controllerUrl, Uri.parse('https://ctrl.fly.dev'));
    expect(saved?.authToken, 'issued-token-manual-secret');

    expect(find.text('Orca Host Status'), findsOneWidget);
    expect(find.text('Stopped'), findsOneWidget);
  });

  testWidgets('QR scan pairs from valid payload and shows error on bad payload',
      (tester) async {
    final storage = FakePairingStorage();
    final pairingClient = FakePairingClient((url, code) async {
      return PairingCredentials(
        controllerUrl: url,
        authToken: 'qr-token',
      );
    });
    ValueChanged<String>? emitQr;

    await tester.pumpWidget(
      LifecycleApp(
        storage: storage,
        pairingClient: pairingClient,
        clientBuilder: (_) => FakeStatusClient(
          () async => const HostStatus(state: OrcaHostState.started),
        ),
        scannerBuilder: (context, onCodeDetected) {
          emitQr = onCodeDetected;
          return const SizedBox(
            key: Key('fake-qr-scanner'),
            height: 120,
          );
        },
      ),
    );
    await tester.pumpAndSettle();

    await tester.tap(find.widgetWithText(OutlinedButton, 'Scan QR Code'));
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('fake-qr-scanner')), findsOneWidget);

    emitQr!('not-a-valid-qr');
    await tester.pumpAndSettle();
    expect(
      find.text('The QR code is not a valid Controller Pairing payload.'),
      findsOneWidget,
    );
    expect(pairingClient.calls, isEmpty);

    emitQr!('{"url":"https://qr-ctrl.fly.dev","code":"qr-code-9"}');
    await tester.pumpAndSettle();

    expect(pairingClient.calls, hasLength(1));
    expect(pairingClient.calls.first.$1, Uri.parse('https://qr-ctrl.fly.dev'));
    expect(pairingClient.calls.first.$2, 'qr-code-9');
    expect((await storage.read())?.authToken, 'qr-token');
    expect(find.text('Orca Host Status'), findsOneWidget);
  });

  testWidgets('explicit Unpair clears credentials and returns to pairing screen',
      (tester) async {
    final storage = FakePairingStorage(
      PairingCredentials(
        controllerUrl: Uri.parse('https://ctrl.fly.dev'),
        authToken: 'active-token',
      ),
    );

    await tester.pumpWidget(
      LifecycleApp(
        storage: storage,
        pairingClient: FakePairingClient(
          (_, _) => throw UnimplementedError(),
        ),
        clientBuilder: (_) => FakeStatusClient(
          () async => const HostStatus(state: OrcaHostState.started),
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text('Orca Host Status'), findsOneWidget);

    await tester.tap(find.widgetWithText(TextButton, 'Unpair'));
    await tester.pumpAndSettle();

    expect(storage.clearCount, 1);
    expect(await storage.read(), isNull);
    expect(find.widgetWithText(AppBar, 'Controller Pairing'), findsOneWidget);
  });

  testWidgets('401 Unauthorized clears credentials and returns to pairing screen',
      (tester) async {
    final storage = FakePairingStorage(
      PairingCredentials(
        controllerUrl: Uri.parse('https://ctrl.fly.dev'),
        authToken: 'revoked-token',
      ),
    );

    await tester.pumpWidget(
      LifecycleApp(
        storage: storage,
        pairingClient: FakePairingClient(
          (_, _) => throw UnimplementedError(),
        ),
        clientBuilder: (_) => FakeStatusClient(() async {
          throw const ControllerException('unauthorized', statusCode: 401);
        }),
      ),
    );
    await tester.pumpAndSettle();

    expect(storage.clearCount, 1);
    expect(await storage.read(), isNull);
    expect(find.widgetWithText(AppBar, 'Controller Pairing'), findsOneWidget);
    expect(
      find.text('Your Controller Pairing session expired. Pair the Lifecycle App again.'),
      findsOneWidget,
    );
  });

  testWidgets('validates manual input and displays Controller Pairing errors',
      (tester) async {
    final storage = FakePairingStorage();
    final pairingClient = FakePairingClient((_, _) async {
      throw const ControllerException('invalid controller pairing code', statusCode: 401);
    });

    await tester.pumpWidget(
      LifecycleApp(
        storage: storage,
        pairingClient: pairingClient,
        clientBuilder: (_) => FakeStatusClient(
          () async => const HostStatus(state: OrcaHostState.started),
        ),
      ),
    );
    await tester.pumpAndSettle();

    await tester.tap(find.widgetWithText(FilledButton, 'Controller Pairing'));
    await tester.pumpAndSettle();

    expect(find.text('Enter the Lifecycle Controller URL.'), findsOneWidget);
    expect(find.text('Enter the Controller Pairing code.'), findsOneWidget);
    expect(pairingClient.calls, isEmpty);

    await tester.enterText(
      find.widgetWithText(TextFormField, 'Lifecycle Controller URL'),
      'https://ctrl.fly.dev',
    );
    await tester.enterText(
      find.widgetWithText(TextFormField, 'Controller Pairing Code'),
      'used-code',
    );
    await tester.tap(find.widgetWithText(FilledButton, 'Controller Pairing'));
    await tester.pumpAndSettle();

    expect(find.text('HTTP 401: invalid controller pairing code'), findsOneWidget);
    expect(await storage.read(), isNull);
    expect(find.widgetWithText(AppBar, 'Controller Pairing'), findsOneWidget);
  });

  testWidgets('401 Unauthorized on Wake clears credentials and returns to pairing',
      (tester) async {
    final storage = FakePairingStorage(
      PairingCredentials(
        controllerUrl: Uri.parse('https://ctrl.fly.dev'),
        authToken: 'revoked-token',
      ),
    );

    await tester.pumpWidget(
      LifecycleApp(
        storage: storage,
        pairingClient: FakePairingClient(
          (_, _) => throw UnimplementedError(),
        ),
        clientBuilder: (_) => FakeStatusClient(
          () async => const HostStatus(state: OrcaHostState.stopped),
          onWake: () async {
            throw const ControllerException('unauthorized', statusCode: 401);
          },
        ),
      ),
    );
    await tester.pumpAndSettle();

    await tester.tap(find.widgetWithText(FilledButton, 'Wake'));
    await tester.pumpAndSettle();

    expect(storage.clearCount, 1);
    expect(await storage.read(), isNull);
    expect(find.widgetWithText(AppBar, 'Controller Pairing'), findsOneWidget);
    expect(
      find.text(
        'Your Controller Pairing session expired. Pair the Lifecycle App again.',
      ),
      findsOneWidget,
    );
  });

  testWidgets('401 Unauthorized on Create Snapshot clears credentials and returns to pairing',
      (tester) async {
    final storage = FakePairingStorage(
      PairingCredentials(
        controllerUrl: Uri.parse('https://ctrl.fly.dev'),
        authToken: 'revoked-token',
      ),
    );

    await tester.pumpWidget(
      LifecycleApp(
        storage: storage,
        pairingClient: FakePairingClient(
          (_, _) => throw UnimplementedError(),
        ),
        clientBuilder: (_) => FakeStatusClient(
          () async => const HostStatus(state: OrcaHostState.started),
          onCreateSnapshot: () async {
            throw const ControllerException('unauthorized', statusCode: 401);
          },
        ),
      ),
    );
    await tester.pumpAndSettle();

    final createSnapshotButton =
        find.widgetWithText(OutlinedButton, 'Create Snapshot');
    await tester.ensureVisible(createSnapshotButton);
    await tester.pumpAndSettle();
    await tester.tap(createSnapshotButton);
    await tester.pumpAndSettle();

    expect(storage.clearCount, 1);
    expect(await storage.read(), isNull);
    expect(find.widgetWithText(AppBar, 'Controller Pairing'), findsOneWidget);
  });
}
