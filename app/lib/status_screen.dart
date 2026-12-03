import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:lifecycle_app/controller_client.dart';
import 'package:lifecycle_app/host_replacement_section.dart';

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

enum _HostAction {
  idle(null),
  loadingStatus(null),
  waking('Waking Orca Host...'),
  stopping('Stopping Orca Host...'),
  creatingSnapshot('Creating snapshot...'),
  replacing('Replacing Orca Host from snapshot...'),
  deletingReplaced('Deleting old Orca Host resources...'),
  pairingMobile('Creating Orca Pairing link...');

  const _HostAction(this.progressText);

  final String? progressText;
}

enum _ErrorTarget {
  status,
  action,
  snapshot,
}

class _HostStatusScreenState extends State<HostStatusScreen> {
  _HostAction _activeAction = _HostAction.loadingStatus;
  bool _loadingSnapshots = false;
  HostStatus? _status;
  List<VolumeSnapshot> _snapshots = const <VolumeSnapshot>[];
  String? _selectedSnapshotId;
  String? _errorMessage;
  String? _actionError;
  String? _snapshotError;
  String? _actionNotice;
  bool _wakeReadyNotice = false;
  bool _loadingRelay = false;
  bool? _relaySignedIn;
  String? _relayError;
  String? _orcaPairingUrl;

  bool get _busy => _activeAction != _HostAction.idle;

  @override
  void initState() {
    super.initState();
    _loadStatus();
  }

  void _resetBusyFlags() {
    _activeAction = _HostAction.idle;
    _loadingSnapshots = false;
  }

  bool _handleError(Object error, {required _ErrorTarget target}) {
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
      final message = error.toString();
      switch (target) {
        case _ErrorTarget.status:
          _errorMessage = message;
        case _ErrorTarget.action:
          _actionError = message;
        case _ErrorTarget.snapshot:
          _snapshotError = message;
      }
    });
    return false;
  }

  Future<void> _loadStatus() async {
    setState(() {
      _activeAction = _HostAction.loadingStatus;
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
        _activeAction = _HostAction.idle;
        if (status.state != OrcaHostState.started) {
          _relaySignedIn = null;
          _relayError = null;
          _orcaPairingUrl = null;
        }
      });
      await _loadSnapshots();
      if (status.state == OrcaHostState.started) {
        await _loadRelayStatus();
      }
    } catch (e) {
      _handleError(e, target: _ErrorTarget.status);
    }
  }

  Future<void> _loadRelayStatus() async {
    if (!mounted) {
      return;
    }
    setState(() {
      _loadingRelay = true;
      _relayError = null;
    });
    try {
      final relay = await widget.client.fetchRelayStatus();
      if (!mounted) {
        return;
      }
      setState(() {
        _relaySignedIn = relay.signedIn;
        _loadingRelay = false;
      });
    } catch (e) {
      if (!mounted) {
        return;
      }
      setState(() {
        _loadingRelay = false;
        _relayError = e.toString();
      });
    }
  }

  Future<void> _createMobilePairing() async {
    if (_busy) {
      return;
    }
    setState(() {
      _activeAction = _HostAction.pairingMobile;
      _actionError = null;
      _actionNotice = null;
    });

    try {
      final offer = await widget.client.createMobilePairing();
      if (!mounted) {
        return;
      }
      setState(() {
        _activeAction = _HostAction.idle;
        _orcaPairingUrl = offer.pairingUrl;
      });
    } catch (e) {
      _handleError(e, target: _ErrorTarget.action);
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
      _handleError(e, target: _ErrorTarget.snapshot);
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
      _activeAction = _HostAction.waking;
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
          _activeAction = _HostAction.idle;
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
        _activeAction = _HostAction.idle;
        if (settled != null) {
          _wakeReadyNotice = true;
        }
      });
    } catch (e) {
      _handleError(e, target: _ErrorTarget.action);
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
      _activeAction = _HostAction.stopping;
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
        _activeAction = _HostAction.idle;
      });
    } catch (e) {
      _handleError(e, target: _ErrorTarget.action);
    }
  }

  Future<void> _createSnapshot() async {
    if (_busy) {
      return;
    }
    setState(() {
      _activeAction = _HostAction.creatingSnapshot;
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
        _activeAction = _HostAction.idle;
        _actionNotice = created.id.isNotEmpty
            ? 'Snapshot ${created.id} requested.'
            : 'Snapshot requested.';
      });
      await _loadSnapshots();
    } catch (e) {
      _handleError(e, target: _ErrorTarget.action);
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
          'Create a new volume and Orca Host from snapshot $snapshotId. The old Orca Host and volume stay until you confirm deletion.',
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
      _activeAction = _HostAction.replacing;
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
        _activeAction = _HostAction.idle;
        _selectedSnapshotId = null;
        if (settled != null) {
          _actionNotice = settled.state == OrcaHostState.started
              ? 'The new Orca Host is ready. Check it in Orca Mobile before you delete the old resources.'
              : 'The new Orca Host is created. Wake and check it before you delete the old resources.';
        }
      });
      await _loadSnapshots();
    } catch (e) {
      _handleError(e, target: _ErrorTarget.action);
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
      _activeAction = _HostAction.deletingReplaced;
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
        _activeAction = _HostAction.idle;
        _actionNotice = 'Old Orca Host resources deleted.';
      });
    } catch (e) {
      _handleError(e, target: _ErrorTarget.action);
    }
  }

  @override
  Widget build(BuildContext context) {
    final canRunLifecycleAction =
        !_busy && _status != null && _status!.state != OrcaHostState.missing;
    final progressText = _activeAction.progressText;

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
                if (_status?.state == OrcaHostState.started) ...[
                  const SizedBox(height: 16),
                  _buildOrcaMobileCard(context),
                ],
                if (_status != null) ...[
                  const SizedBox(height: 16),
                  HostReplacementSection(
                    busy: _busy,
                    loadingSnapshots: _loadingSnapshots,
                    snapshots: _snapshots,
                    selectedSnapshotId: _selectedSnapshotId,
                    snapshotError: _snapshotError,
                    pendingReplacement: _status?.pendingReplacement,
                    onRefreshSnapshots: _loadSnapshots,
                    onSelectSnapshot: (id) {
                      setState(() {
                        _selectedSnapshotId = id;
                      });
                    },
                    onCreateSnapshot: _createSnapshot,
                    onReplaceHost: _confirmAndReplaceHost,
                    onDeleteOldHost: _confirmAndDeleteOldHost,
                  ),
                ],
              ],
            ),
          ),
        ),
      ),
    );
  }

  Widget _buildOrcaMobileCard(BuildContext context) {
    final relayText = _loadingRelay
        ? 'Checking...'
        : _relayError != null
            ? 'Unavailable'
            : _relaySignedIn == true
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
            if (_relayError != null) ...[
              const SizedBox(height: 4),
              Text(
                _relayError!,
                style: TextStyle(
                  color: Theme.of(context).colorScheme.error,
                ),
              ),
            ],
            const SizedBox(height: 12),
            FilledButton.icon(
              onPressed: _busy ? null : _createMobilePairing,
              icon: const Icon(Icons.phonelink_setup),
              label: const Text('Pair Orca Mobile'),
            ),
            if (_orcaPairingUrl != null) ...[
              const SizedBox(height: 12),
              SelectableText(_orcaPairingUrl!),
              const SizedBox(height: 8),
              OutlinedButton.icon(
                onPressed: () async {
                  await Clipboard.setData(
                    ClipboardData(text: _orcaPairingUrl!),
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

  Widget _buildBody(BuildContext context) {
    if (_activeAction == _HostAction.loadingStatus) {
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
