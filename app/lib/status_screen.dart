import 'package:flutter/material.dart';
import 'package:lifecycle_app/controller_client.dart';

/// Displays the current Orca Host status from the Lifecycle Controller.
class HostStatusScreen extends StatefulWidget {
  const HostStatusScreen({
    super.key,
    required this.client,
    this.onUnauthorized,
    this.onUnpair,
    this.wakePollInterval = const Duration(seconds: 2),
    this.wakeTimeout = const Duration(seconds: 60),
    this.now,
    this.pollDelay,
  });

  final ControllerClient client;
  final VoidCallback? onUnauthorized;
  final VoidCallback? onUnpair;
  final Duration wakePollInterval;
  final Duration wakeTimeout;
  final DateTime Function()? now;
  final Future<void> Function(Duration)? pollDelay;

  @override
  State<HostStatusScreen> createState() => _HostStatusScreenState();
}

class _StateCopy {
  const _StateCopy({
    required this.label,
    required this.description,
    required this.icon,
    required this.color,
  });

  final String label;
  final String description;
  final IconData icon;
  final Color color;
}

const _stateCopyByState = <OrcaHostState, _StateCopy>{
  OrcaHostState.stopped: _StateCopy(
    label: 'Stopped',
    description:
        'The Orca Host is stopped. Host State stays safe while stopped.',
    icon: Icons.power_settings_new,
    color: Colors.grey,
  ),
  OrcaHostState.starting: _StateCopy(
    label: 'Starting',
    description:
        'The Orca Host is starting. Wait until the status changes to Started.',
    icon: Icons.hourglass_top,
    color: Colors.orange,
  ),
  OrcaHostState.started: _StateCopy(
    label: 'Started',
    description: 'The Orca Host is started. Open Orca Mobile to work.',
    icon: Icons.check_circle,
    color: Colors.green,
  ),
  OrcaHostState.stopping: _StateCopy(
    label: 'Stopping',
    description:
        'The Orca Host is stopping. Wait until the status changes to Stopped.',
    icon: Icons.hourglass_bottom,
    color: Colors.orange,
  ),
  OrcaHostState.missing: _StateCopy(
    label: 'Missing',
    description:
        'The Orca Host is missing. Check the Installation or run Host Replacement.',
    icon: Icons.warning_amber,
    color: Colors.red,
  ),
};

class _HostStatusScreenState extends State<HostStatusScreen> {
  bool _loading = true;
  bool _waking = false;
  bool _stopping = false;
  bool _loadingSnapshots = false;
  bool _creatingSnapshot = false;
  bool _replacing = false;
  bool _deletingReplaced = false;
  HostStatus? _status;
  List<VolumeSnapshot> _snapshots = const <VolumeSnapshot>[];
  String? _selectedSnapshotId;
  String? _errorMessage;
  String? _actionError;
  String? _snapshotError;
  String? _actionNotice;
  bool _wakeReadyNotice = false;

  bool get _busy =>
      _loading ||
      _waking ||
      _stopping ||
      _creatingSnapshot ||
      _replacing ||
      _deletingReplaced;

  @override
  void initState() {
    super.initState();
    _loadStatus();
  }

  void _resetBusyFlags() {
    _loading = false;
    _waking = false;
    _stopping = false;
    _loadingSnapshots = false;
    _creatingSnapshot = false;
    _replacing = false;
    _deletingReplaced = false;
  }

  bool _handleError(Object error, {required bool isAction}) {
    if (!mounted) {
      return true;
    }
    if (error is ControllerException &&
        error.statusCode == 401 &&
        widget.onUnauthorized != null) {
      setState(_resetBusyFlags);
      widget.onUnauthorized!();
      return true;
    }
    setState(() {
      _resetBusyFlags();
      if (isAction) {
        _actionError = error.toString();
      } else {
        _errorMessage = error.toString();
      }
    });
    return false;
  }

  Future<void> _loadStatus() async {
    setState(() {
      _loading = true;
      _errorMessage = null;
      _actionError = null;
    });

    try {
      final status = await widget.client.fetchStatus();
      if (!mounted) {
        return;
      }
      setState(() {
        _status = status;
        _loading = false;
      });
      await _loadSnapshots();
    } catch (e) {
      _handleError(e, isAction: false);
    }
  }

  Future<void> _loadSnapshots() async {
    if (!mounted) {
      return;
    }
    setState(() {
      _loadingSnapshots = true;
      _snapshotError = null;
    });

    try {
      final snapshots = await widget.client.listSnapshots();
      if (!mounted) {
        return;
      }
      setState(() {
        _snapshots = snapshots;
        _loadingSnapshots = false;
        if (_selectedSnapshotId != null &&
            !snapshots.any((s) => s.id == _selectedSnapshotId)) {
          _selectedSnapshotId = null;
        }
      });
    } catch (e) {
      if (!mounted) {
        return;
      }
      if (e is ControllerException &&
          e.statusCode == 401 &&
          widget.onUnauthorized != null) {
        setState(_resetBusyFlags);
        widget.onUnauthorized!();
        return;
      }
      setState(() {
        _loadingSnapshots = false;
        _snapshotError = e.toString();
      });
    }
  }

  Future<HostStatus?> _pollUntil({
    required bool Function(HostStatus status) isDone,
    required String timeoutMessage,
  }) async {
    final currentNow = widget.now ?? DateTime.now;
    final delayFn = widget.pollDelay ?? Future<void>.delayed;
    final startedAt = currentNow();
    var waited = Duration.zero;

    while (mounted) {
      await delayFn(widget.wakePollInterval);
      waited += widget.wakePollInterval;
      if (!mounted) {
        return null;
      }

      final status = await widget.client.fetchStatus();
      if (!mounted) {
        return null;
      }
      setState(() {
        _status = status;
      });

      if (isDone(status)) {
        return status;
      }
      if (status.state == OrcaHostState.missing) {
        setState(() {
          _actionError = 'The Orca Host is missing.';
        });
        return null;
      }

      final timedOut = widget.now != null
          ? widget.now!().difference(startedAt) >= widget.wakeTimeout
          : waited >= widget.wakeTimeout ||
              DateTime.now().difference(startedAt) >= widget.wakeTimeout;
      if (timedOut) {
        setState(() {
          _actionError = timeoutMessage;
        });
        return null;
      }
    }
    return null;
  }

  Future<void> _wakeHost() async {
    if (_busy) {
      return;
    }
    setState(() {
      _waking = true;
      _actionError = null;
      _actionNotice = null;
      _wakeReadyNotice = false;
    });

    try {
      final wakeStatus = await widget.client.wake();
      if (!mounted) {
        return;
      }
      setState(() {
        _status = wakeStatus;
      });
      if (wakeStatus.state == OrcaHostState.started) {
        setState(() {
          _waking = false;
          _wakeReadyNotice = true;
        });
        return;
      }

      final settled = await _pollUntil(
        isDone: (status) => status.state == OrcaHostState.started,
        timeoutMessage:
            'The Orca Host did not start within 60 seconds. Check status or try Wake again.',
      );
      if (!mounted) {
        return;
      }
      setState(() {
        _waking = false;
        if (settled != null) {
          _wakeReadyNotice = true;
        }
      });
    } catch (e) {
      _handleError(e, isAction: true);
    }
  }

  Future<void> _confirmAndStopHost() async {
    if (_busy) {
      return;
    }

    final confirmed = await showDialog<bool>(
      context: context,
      builder: (dialogContext) => AlertDialog(
        title: const Text('Stop Orca Host?'),
        content: const Text(
          'Running agents and terminals end when the Orca Host stops. Your Host State stays safe.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.of(dialogContext).pop(false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.of(dialogContext).pop(true),
            child: const Text('Confirm Stop'),
          ),
        ],
      ),
    );

    if (confirmed != true || !mounted) {
      return;
    }

    setState(() {
      _stopping = true;
      _actionError = null;
      _actionNotice = null;
      _wakeReadyNotice = false;
    });

    try {
      final stopStatus = await widget.client.stop();
      if (!mounted) {
        return;
      }
      setState(() {
        _status = stopStatus;
        _stopping = false;
      });
    } catch (e) {
      _handleError(e, isAction: true);
    }
  }

  Future<void> _createSnapshot() async {
    if (_busy) {
      return;
    }
    setState(() {
      _creatingSnapshot = true;
      _actionError = null;
      _snapshotError = null;
      _actionNotice = null;
    });

    try {
      final created = await widget.client.createSnapshot();
      if (!mounted) {
        return;
      }
      setState(() {
        _creatingSnapshot = false;
        _actionNotice = created.id.isNotEmpty
            ? 'Snapshot ${created.id} requested.'
            : 'Snapshot requested.';
      });
      await _loadSnapshots();
    } catch (e) {
      _handleError(e, isAction: true);
    }
  }

  Future<void> _confirmAndReplaceHost(String snapshotId) async {
    if (_busy) {
      return;
    }

    final confirmed = await showDialog<bool>(
      context: context,
      builder: (dialogContext) => AlertDialog(
        title: const Text('Replace Orca Host?'),
        content: Text(
          'Create a new Fly Volume and Orca Host from snapshot $snapshotId. The old Orca Host and volume stay until you confirm deletion.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.of(dialogContext).pop(false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.of(dialogContext).pop(true),
            child: const Text('Confirm Replace'),
          ),
        ],
      ),
    );

    if (confirmed != true || !mounted) {
      return;
    }

    setState(() {
      _replacing = true;
      _actionError = null;
      _actionNotice = null;
      _wakeReadyNotice = false;
    });

    try {
      final result = await widget.client.replaceHost(snapshotId);
      if (!mounted) {
        return;
      }
      setState(() {
        _status = HostStatus(
          state: OrcaHostState.starting,
          hostId: result.hostId,
          volumeId: result.volumeId,
          pendingReplacement: result.pendingReplacement,
        );
      });

      final settled = await _pollUntil(
        isDone: (status) =>
            status.state == OrcaHostState.started ||
            status.state == OrcaHostState.stopped,
        timeoutMessage:
            'The replacement Orca Host did not settle within 60 seconds. Check status before deleting old resources.',
      );
      if (!mounted) {
        return;
      }
      setState(() {
        _replacing = false;
        _selectedSnapshotId = null;
        if (settled != null) {
          _actionNotice = settled.state == OrcaHostState.started
              ? 'The new Orca Host is ready. Check it in Orca Mobile before you delete the old resources.'
              : 'The new Orca Host is created. Wake and check it before you delete the old resources.';
        }
      });
      await _loadSnapshots();
    } catch (e) {
      _handleError(e, isAction: true);
    }
  }

  Future<void> _confirmAndDeleteOldHost(PendingReplacement pending) async {
    if (_busy) {
      return;
    }

    final oldHostLabel = pending.hostId ?? 'none';
    final oldVolLabel = pending.volumeId ?? 'none';
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (dialogContext) => AlertDialog(
        title: const Text('Delete Old Orca Host?'),
        content: Text(
          'This deletes old Orca Host ($oldHostLabel) and old volume ($oldVolLabel). Confirm only after you check the new Orca Host.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.of(dialogContext).pop(false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.of(dialogContext).pop(true),
            child: const Text('Confirm Delete'),
          ),
        ],
      ),
    );

    if (confirmed != true || !mounted) {
      return;
    }

    setState(() {
      _deletingReplaced = true;
      _actionError = null;
      _actionNotice = null;
    });

    try {
      await widget.client.confirmDeleteReplaced();
      if (!mounted) {
        return;
      }
      final refreshed = await widget.client.fetchStatus();
      if (!mounted) {
        return;
      }
      setState(() {
        _status = refreshed;
        _deletingReplaced = false;
        _actionNotice = 'Old Orca Host resources deleted.';
      });
    } catch (e) {
      _handleError(e, isAction: true);
    }
  }

  String? _activeProgressText() {
    if (_waking) return 'Waking Orca Host...';
    if (_stopping) return 'Stopping Orca Host...';
    if (_creatingSnapshot) return 'Creating snapshot...';
    if (_replacing) return 'Replacing Orca Host from snapshot...';
    if (_deletingReplaced) return 'Deleting old Orca Host resources...';
    return null;
  }

  @override
  Widget build(BuildContext context) {
    final canRunLifecycleAction =
        !_busy && _status != null && _status!.state != OrcaHostState.missing;
    final progressText = _activeProgressText();
    final pendingReplacement = _status?.pendingReplacement;
    final canReplace = !_busy &&
        _status != null &&
        pendingReplacement == null &&
        _selectedSnapshotId != null;

    return Scaffold(
      appBar: AppBar(
        title: const Text('Orca Host Status'),
        actions: [
          if (widget.onUnpair != null)
            TextButton(
              onPressed: widget.onUnpair,
              child: const Text('Unpair'),
            ),
        ],
      ),
      body: Center(
        child: SingleChildScrollView(
          padding: const EdgeInsets.all(20),
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 420),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                _buildBody(context),
                if (progressText != null) ...[
                  const SizedBox(height: 12),
                  Card(
                    child: Padding(
                      padding: const EdgeInsets.all(16),
                      child: Row(
                        children: [
                          const SizedBox(
                            width: 20,
                            height: 20,
                            child: CircularProgressIndicator(strokeWidth: 2),
                          ),
                          const SizedBox(width: 12),
                          Expanded(child: Text(progressText)),
                        ],
                      ),
                    ),
                  ),
                ],
                if (_wakeReadyNotice) ...[
                  const SizedBox(height: 12),
                  Card(
                    color: Theme.of(context).colorScheme.primaryContainer,
                    child: const Padding(
                      padding: EdgeInsets.all(16),
                      child: Text(
                        'The Orca Host is ready. Open Orca Mobile now.',
                      ),
                    ),
                  ),
                ],
                if (_actionNotice != null) ...[
                  const SizedBox(height: 12),
                  Card(
                    color: Theme.of(context).colorScheme.primaryContainer,
                    child: Padding(
                      padding: const EdgeInsets.all(16),
                      child: Text(_actionNotice!),
                    ),
                  ),
                ],
                if (_actionError != null) ...[
                  const SizedBox(height: 12),
                  Card(
                    color: Theme.of(context).colorScheme.errorContainer,
                    child: Padding(
                      padding: const EdgeInsets.all(16),
                      child: Text(_actionError!),
                    ),
                  ),
                ],
                const SizedBox(height: 16),
                Row(
                  children: [
                    Expanded(
                      child: FilledButton.icon(
                        onPressed: canRunLifecycleAction ? _wakeHost : null,
                        icon: const Icon(Icons.play_arrow),
                        label: const Text('Wake'),
                      ),
                    ),
                    const SizedBox(width: 12),
                    Expanded(
                      child: OutlinedButton.icon(
                        onPressed:
                            canRunLifecycleAction ? _confirmAndStopHost : null,
                        icon: const Icon(Icons.stop),
                        label: const Text('Stop'),
                      ),
                    ),
                  ],
                ),
                const SizedBox(height: 12),
                FilledButton.icon(
                  onPressed: _busy ? null : _loadStatus,
                  icon: const Icon(Icons.refresh),
                  label: const Text('Refresh'),
                ),
                if (pendingReplacement != null) ...[
                  const SizedBox(height: 16),
                  _buildPendingReplacementCard(context, pendingReplacement),
                ],
                if (_status != null) ...[
                  const SizedBox(height: 16),
                  _buildSnapshotsCard(
                    context,
                    canReplace: canReplace,
                    hasPendingReplacement: pendingReplacement != null,
                  ),
                ],
              ],
            ),
          ),
        ),
      ),
    );
  }

  Widget _buildPendingReplacementCard(
    BuildContext context,
    PendingReplacement pending,
  ) {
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
              onPressed:
                  _busy ? null : () => _confirmAndDeleteOldHost(pending),
              icon: const Icon(Icons.delete_forever),
              label: const Text('Delete Old Host'),
            ),
          ],
        ),
      ),
    );
  }

  Widget _buildSnapshotsCard(
    BuildContext context, {
    required bool canReplace,
    required bool hasPendingReplacement,
  }) {
    return Card(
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
                  onPressed: _busy || _loadingSnapshots ? null : _loadSnapshots,
                  icon: const Icon(Icons.refresh),
                ),
              ],
            ),
            if (_loadingSnapshots) ...[
              const SizedBox(height: 8),
              const LinearProgressIndicator(),
            ],
            if (_snapshotError != null) ...[
              const SizedBox(height: 8),
              Text(
                _snapshotError!,
                style: TextStyle(color: Theme.of(context).colorScheme.error),
              ),
            ],
            if (!_loadingSnapshots &&
                _snapshotError == null &&
                _snapshots.isEmpty) ...[
              const SizedBox(height: 8),
              const Text('No snapshots found.'),
            ],
            if (_snapshots.isNotEmpty) ...[
              const SizedBox(height: 8),
              for (final snap in _snapshots) _buildSnapshotTile(snap),
            ],
            if (hasPendingReplacement) ...[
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
                    onPressed: _busy ? null : _createSnapshot,
                    icon: const Icon(Icons.add_a_photo_outlined),
                    label: const Text('Create Snapshot'),
                  ),
                ),
                const SizedBox(width: 12),
                Expanded(
                  child: FilledButton.icon(
                    onPressed: canReplace
                        ? () => _confirmAndReplaceHost(_selectedSnapshotId!)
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
    );
  }

  Widget _buildSnapshotTile(VolumeSnapshot snap) {
    final isReady = snap.status.toLowerCase() == 'created';
    final isSelected = _selectedSnapshotId == snap.id;
    final details = <String>[
      'Status: ${snap.status}',
      if (snap.sizeBytes != null) '${snap.sizeBytes} bytes',
      if (snap.createdAt != null) snap.createdAt!.toUtc().toIso8601String(),
    ].join(' · ');

    return ListTile(
      dense: true,
      contentPadding: EdgeInsets.zero,
      enabled: isReady && !_busy,
      selected: isSelected,
      leading: Icon(
        isSelected
            ? Icons.radio_button_checked
            : Icons.radio_button_unchecked,
      ),
      title: Text(snap.id),
      subtitle: Text(details),
      onTap: isReady && !_busy
          ? () {
              setState(() {
                _selectedSnapshotId = isSelected ? null : snap.id;
              });
            }
          : null,
    );
  }

  Widget _buildBody(BuildContext context) {
    if (_loading) {
      return const Card(
        child: Padding(
          padding: EdgeInsets.all(24),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              CircularProgressIndicator(),
              SizedBox(height: 16),
              Text('Checking Orca Host status...'),
            ],
          ),
        ),
      );
    }

    if (_errorMessage != null) {
      return Card(
        child: Padding(
          padding: const EdgeInsets.all(24),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(
                'Could not load Orca Host status.',
                style: Theme.of(context).textTheme.titleMedium,
              ),
              const SizedBox(height: 8),
              Text(_errorMessage!),
            ],
          ),
        ),
      );
    }

    final status = _status!;
    final copy = _stateCopyByState[status.state]!;

    return Card(
      child: Padding(
        padding: const EdgeInsets.all(24),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Icon(copy.icon, color: copy.color, size: 28),
                const SizedBox(width: 12),
                Text(
                  copy.label,
                  style: Theme.of(context).textTheme.headlineSmall,
                ),
              ],
            ),
            const SizedBox(height: 12),
            Text(copy.description),
            if (status.hostId != null) ...[
              const SizedBox(height: 12),
              Text(
                'Host ID: ${status.hostId}',
                style: Theme.of(context).textTheme.bodySmall,
              ),
            ],
          ],
        ),
      ),
    );
  }
}
