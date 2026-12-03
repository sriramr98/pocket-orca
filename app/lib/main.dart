import 'package:flutter/material.dart';
import 'package:lifecycle_app/controller_client.dart';
import 'package:lifecycle_app/status_screen.dart';

void main() {
  const controllerUrl = String.fromEnvironment(
    'CONTROLLER_URL',
    defaultValue: 'http://127.0.0.1:8080',
  );
  const authToken = String.fromEnvironment(
    'CONTROLLER_AUTH_TOKEN',
    defaultValue: '',
  );

  final client = HttpControllerClient(
    baseUrl: Uri.parse(controllerUrl),
    authToken: authToken,
  );

  runApp(LifecycleApp(client: client));
}

/// Root widget for the Lifecycle App.
class LifecycleApp extends StatelessWidget {
  const LifecycleApp({
    super.key,
    required this.client,
  });

  final ControllerClient client;

  @override
  Widget build(BuildContext context) {
    return MaterialApp(
      title: 'Lifecycle App',
      theme: ThemeData(
        colorScheme: ColorScheme.fromSeed(seedColor: Colors.blueGrey),
        useMaterial3: true,
      ),
      home: HostStatusScreen(client: client),
    );
  }
}
