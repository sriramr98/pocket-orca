import 'package:flutter/material.dart';
import 'package:lifecycle_app/models/controller_models.dart';

/// Displays Host State snapshots, Host Replacement actions, and pending old-host cleanup.
class HostReplacementSection extends StatelessWidget {
  const HostReplacementSection({
    super.key,
    required this.busy,
    required this.loadingSnapshots,
    required this.snapshots,
    required this.selectedSnapshotId,
    required this.snapshotError,
    required this.pendingReplacement,
    required this.onRefreshSnapshots,
    required this.onSelectSnapshot,
    required this.onCreateSnapshot,
    required this.onReplaceHost,
    required this.onDeleteOldHost,
  });

  final bool busy;
  final bool loadingSnapshots;
  final List<VolumeSnapshot> snapshots;
  final String? selectedSnapshotId;
  final String? snapshotError;
  final PendingReplacement? pendingReplacement;
  final VoidCallback onRefreshSnapshots;
  final ValueChanged<String?> onSelectSnapshot;
  final VoidCallback onCreateSnapshot;
  final ValueChanged<String> onReplaceHost;
  final ValueChanged<PendingReplacement> onDeleteOldHost;

  @override
  Widget build(BuildContext context) {
    final hasPending = pendingReplacement != null;
    final canReplace = !busy && !hasPending && selectedSnapshotId != null;

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (pendingReplacement != null) ...[
          _PendingReplacementCard(
            pending: pendingReplacement!,
            busy: busy,
            onDeleteOldHost: onDeleteOldHost,
          ),
          const SizedBox(height: 16),
        ],
        Card(
          child: Padding(
            padding: const EdgeInsets.all(16),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Row(
                  children: [
                    Expanded(
                      child: Text(
                        'Snapshots',
                        style: Theme.of(context).textTheme.titleMedium,
                      ),
                    ),
                    IconButton(
                      tooltip: 'Refresh Snapshots',
                      onPressed:
                          busy || loadingSnapshots ? null : onRefreshSnapshots,
                      icon: const Icon(Icons.refresh),
                    ),
                  ],
                ),
                if (loadingSnapshots) ...[
                  const SizedBox(height: 8),
                  const LinearProgressIndicator(),
                ],
                if (snapshotError != null) ...[
                  const SizedBox(height: 8),
                  Text(
                    snapshotError!,
                    style: TextStyle(
                      color: Theme.of(context).colorScheme.error,
                    ),
                  ),
                ],
                if (!loadingSnapshots &&
                    snapshotError == null &&
                    snapshots.isEmpty) ...[
                  const SizedBox(height: 8),
                  const Text('No snapshots found.'),
                ],
                if (snapshots.isNotEmpty) ...[
                  const SizedBox(height: 8),
                  for (final snap in snapshots)
                    _SnapshotTile(
                      snapshot: snap,
                      busy: busy,
                      selected: selectedSnapshotId == snap.id,
                      onSelect: onSelectSnapshot,
                    ),
                ],
                if (hasPending) ...[
                  const SizedBox(height: 8),
                  const Text(
                    'Delete the old Orca Host before running Host Replacement again.',
                  ),
                ],
                const SizedBox(height: 12),
                Row(
                  children: [
                    Expanded(
                      child: OutlinedButton.icon(
                        onPressed: busy ? null : onCreateSnapshot,
                        icon: const Icon(Icons.add_a_photo_outlined),
                        label: const Text('Create Snapshot'),
                      ),
                    ),
                    const SizedBox(width: 12),
                    Expanded(
                      child: FilledButton.icon(
                        onPressed: canReplace
                            ? () => onReplaceHost(selectedSnapshotId!)
                            : null,
                        icon: const Icon(Icons.swap_horiz),
                        label: const Text('Replace Orca Host'),
                      ),
                    ),
                  ],
                ),
              ],
            ),
          ),
        ),
      ],
    );
  }
}

class _PendingReplacementCard extends StatelessWidget {
  const _PendingReplacementCard({
    required this.pending,
    required this.busy,
    required this.onDeleteOldHost,
  });

  final PendingReplacement pending;
  final bool busy;
  final ValueChanged<PendingReplacement> onDeleteOldHost;

  @override
  Widget build(BuildContext context) {
    return Card(
      color: Theme.of(context).colorScheme.tertiaryContainer,
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(
              'Pending Old Host Deletion',
              style: Theme.of(context).textTheme.titleMedium,
            ),
            const SizedBox(height: 8),
            const Text(
              'The Lifecycle Controller keeps old Orca Host resources until you confirm deletion.',
            ),
            const SizedBox(height: 8),
            if (pending.hostId != null) Text('Old Host ID: ${pending.hostId}'),
            if (pending.volumeId != null)
              Text('Old Volume ID: ${pending.volumeId}'),
            const SizedBox(height: 12),
            FilledButton.icon(
              onPressed: busy ? null : () => onDeleteOldHost(pending),
              icon: const Icon(Icons.delete_forever),
              label: const Text('Delete Old Host'),
            ),
          ],
        ),
      ),
    );
  }
}

class _SnapshotTile extends StatelessWidget {
  const _SnapshotTile({
    required this.snapshot,
    required this.busy,
    required this.selected,
    required this.onSelect,
  });

  final VolumeSnapshot snapshot;
  final bool busy;
  final bool selected;
  final ValueChanged<String?> onSelect;

  @override
  Widget build(BuildContext context) {
    final isReady = snapshot.status.toLowerCase() == 'created';
    final details = <String>[
      'Status: ${snapshot.status}',
      if (snapshot.sizeBytes != null) '${snapshot.sizeBytes} bytes',
      if (snapshot.createdAt != null)
        snapshot.createdAt!.toUtc().toIso8601String(),
    ].join(' · ');

    return ListTile(
      dense: true,
      contentPadding: EdgeInsets.zero,
      enabled: isReady && !busy,
      selected: selected,
      leading: Icon(
        selected ? Icons.radio_button_checked : Icons.radio_button_unchecked,
      ),
      title: Text(snapshot.id),
      subtitle: Text(details),
      onTap: isReady && !busy
          ? () => onSelect(selected ? null : snapshot.id)
          : null,
    );
  }
}
