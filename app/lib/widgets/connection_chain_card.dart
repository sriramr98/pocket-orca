import 'package:flutter/material.dart';
import 'package:lifecycle_app/models/controller_models.dart';

/// Displays how the Lifecycle App connects through the Lifecycle Controller to the Orca Host.
class ConnectionChainCard extends StatelessWidget {
  const ConnectionChainCard({
    super.key,
    required this.controllerUrl,
    required this.status,
    this.relaySignedIn,
  });

  final Uri? controllerUrl;
  final HostStatus status;
  final bool? relaySignedIn;

  @override
  Widget build(BuildContext context) {
    final controllerText = controllerUrl?.toString() ?? 'Paired';
    final hostLabel = status.hostApp ?? 'Fly Machine';
    final regionLabel = status.region ?? '-';
    final machineLabel = status.hostId ?? '-';
    final relayLabel = relaySignedIn == true
        ? 'Signed in (Orca Relay)'
        : relaySignedIn == false
            ? 'Not signed in'
            : 'Check when Started';

    return Card(
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(
              'Connection Chain',
              style: Theme.of(context).textTheme.titleMedium,
            ),
            const SizedBox(height: 8),
            Text('Lifecycle App -> Lifecycle Controller: $controllerText'),
            const SizedBox(height: 4),
            Text(
              'Lifecycle Controller -> Orca Host: $hostLabel ($machineLabel, $regionLabel)',
            ),
            const SizedBox(height: 4),
            Text('Orca Host -> Orca Mobile: $relayLabel'),
          ],
        ),
      ),
    );
  }
}
