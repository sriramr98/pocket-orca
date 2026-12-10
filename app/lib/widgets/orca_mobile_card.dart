import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

/// Displays Orca Relay status and generates short-lived Orca Pairing links for Orca Mobile.
class OrcaMobileCard extends StatelessWidget {
  const OrcaMobileCard({
    super.key,
    required this.busy,
    required this.loadingRelay,
    required this.relaySignedIn,
    required this.relayError,
    required this.orcaPairingUrl,
    required this.onPairMobile,
  });

  final bool busy;
  final bool loadingRelay;
  final bool? relaySignedIn;
  final String? relayError;
  final String? orcaPairingUrl;
  final VoidCallback onPairMobile;

  @override
  Widget build(BuildContext context) {
    final relayText = loadingRelay
        ? 'Checking...'
        : relayError != null
            ? 'Unavailable'
            : relaySignedIn == true
                ? 'Signed in'
                : 'Not signed in';

    return Card(
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(
              'Orca Mobile',
              style: Theme.of(context).textTheme.titleMedium,
            ),
            const SizedBox(height: 8),
            Text('Orca Relay: $relayText'),
            if (relayError != null) ...[
              const SizedBox(height: 4),
              Text(
                relayError!,
                style: TextStyle(
                  color: Theme.of(context).colorScheme.error,
                ),
              ),
            ],
            const SizedBox(height: 12),
            FilledButton.icon(
              onPressed: busy ? null : onPairMobile,
              icon: const Icon(Icons.phonelink_setup),
              label: const Text('Pair Orca Mobile'),
            ),
            if (orcaPairingUrl != null) ...[
              const SizedBox(height: 12),
              SelectableText(orcaPairingUrl!),
              const SizedBox(height: 8),
              OutlinedButton.icon(
                onPressed: () async {
                  await Clipboard.setData(
                    ClipboardData(text: orcaPairingUrl!),
                  );
                  if (!context.mounted) {
                    return;
                  }
                  ScaffoldMessenger.of(context).showSnackBar(
                    const SnackBar(
                      content: Text('Copied Orca Pairing link.'),
                    ),
                  );
                },
                icon: const Icon(Icons.copy),
                label: const Text('Copy Link'),
              ),
            ],
          ],
        ),
      ),
    );
  }
}
