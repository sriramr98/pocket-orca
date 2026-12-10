import 'package:flutter/material.dart';
import 'package:lifecycle_app/screens/pairing_screen.dart';
import 'package:lifecycle_app/screens/status_screen.dart';
import 'package:lifecycle_app/services/controller_client.dart';
import 'package:lifecycle_app/services/pairing_storage.dart';

/// Builds a [ControllerClient] for the paired [credentials].
typedef ControllerClientBuilder = ControllerClient Function(
  PairingCredentials credentials,
);

void main() {
  final storage = SecurePairingStorage();
  final pairingClient = HttpControllerPairingClient();

  runApp(
    LifecycleApp(
      storage: storage,
      pairingClient: pairingClient,
      clientBuilder: (credentials) => HttpControllerClient(
        baseUrl: credentials.controllerUrl,
        authToken: credentials.authToken,
      ),
    ),
  );
}

/// Root widget for the Lifecycle App.
class LifecycleApp extends StatefulWidget {
  const LifecycleApp({
    super.key,
    required this.storage,
    required this.pairingClient,
    required this.clientBuilder,
    this.scannerBuilder,
  });

  final PairingStorage storage;
  final ControllerPairingClient pairingClient;
  final ControllerClientBuilder clientBuilder;
  final QrScannerBuilder? scannerBuilder;

  @override
  State<LifecycleApp> createState() => _LifecycleAppState();
}

class _LifecycleAppState extends State<LifecycleApp> {
  bool _loadingCredentials = true;
  ControllerClient? _client;
  Uri? _controllerUrl;
  String? _pairingNotice;

  @override
  void initState() {
    super.initState();
    _loadStoredCredentials();
  }

  Future<void> _loadStoredCredentials() async {
    final credentials = await widget.storage.read();
    if (!mounted) {
      return;
    }
    setState(() {
      _client =
          credentials == null ? null : widget.clientBuilder(credentials);
      _controllerUrl = credentials?.controllerUrl;
      _loadingCredentials = false;
    });
  }

  Future<void> _handlePaired(PairingCredentials credentials) async {
    await widget.storage.save(credentials);
    if (!mounted) {
      return;
    }
    setState(() {
      _client = widget.clientBuilder(credentials);
      _controllerUrl = credentials.controllerUrl;
      _pairingNotice = null;
    });
  }

  Future<void> _clearSession({String? notice}) async {
    await widget.storage.clear();
    if (!mounted) {
      return;
    }
    setState(() {
      _client = null;
      _controllerUrl = null;
      _pairingNotice = notice;
    });
  }

  @override
  Widget build(BuildContext context) {
    Widget home;
    if (_loadingCredentials) {
      home = const Scaffold(
        body: Center(
          child: CircularProgressIndicator(),
        ),
      );
    } else if (_client != null) {
      home = HostStatusScreen(
        client: _client!,
        controllerUrl: _controllerUrl,
        onUnpair: () => _clearSession(),
        onUnauthorized: () => _clearSession(
          notice:
              'Your Controller Pairing session expired. Pair the Lifecycle App again.',
        ),
      );
    } else {
      home = ControllerPairingScreen(
        pairingClient: widget.pairingClient,
        onPaired: _handlePaired,
        noticeMessage: _pairingNotice,
        scannerBuilder: widget.scannerBuilder,
      );
    }

    return MaterialApp(
      title: 'Lifecycle App',
      theme: ThemeData(
        colorScheme: ColorScheme.fromSeed(seedColor: Colors.blueGrey),
        useMaterial3: true,
      ),
      home: home,
    );
  }
}
