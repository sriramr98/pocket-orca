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
  HostStatus? _status;
  String? _errorMessage;
  String? _actionError;
  bool _wakeReadyNotice = false;

  bool get _busy => _loading || _waking || _stopping;

  @override
  void initState() {
    super.initState();
    _loadStatus();
  }

  bool _handleError(Object error, {required bool isAction}) {
    if (!mounted) {
      return true;
    }
    if (error is ControllerException &&
        error.statusCode == 401 &&
        widget.onUnauthorized != null) {
      setState(() {
        _loading = false;
        _waking = false;
        _stopping = false;
      });
      widget.onUnauthorized!();
      return true;
    }
    setState(() {
      _loading = false;
      _waking = false;
      _stopping = false;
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
    } catch (e) {
      _handleError(e, isAction: false);
    }
  }

  Future<void> _wakeHost() async {
    if (_busy) {
      return;
    }
    setState(() {
      _waking = true;
      _actionError = null;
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

      final currentNow = widget.now ?? DateTime.now;
      final delayFn = widget.pollDelay ?? Future<void>.delayed;
      final startedAt = currentNow();
      var waited = Duration.zero;

      while (mounted) {
        await delayFn(widget.wakePollInterval);
        waited += widget.wakePollInterval;
        if (!mounted) {
          return;
        }

        final status = await widget.client.fetchStatus();
        if (!mounted) {
          return;
        }
        setState(() {
          _status = status;
        });

        if (status.state == OrcaHostState.started) {
          setState(() {
            _waking = false;
            _wakeReadyNotice = true;
          });
          return;
        }
        if (status.state == OrcaHostState.missing) {
          setState(() {
            _waking = false;
            _actionError = 'The Orca Host is missing.';
          });
          return;
        }

        final timedOut = widget.now != null
            ? widget.now!().difference(startedAt) >= widget.wakeTimeout
            : waited >= widget.wakeTimeout ||
                DateTime.now().difference(startedAt) >= widget.wakeTimeout;
        if (timedOut) {
          setState(() {
            _waking = false;
            _actionError =
                'The Orca Host did not start within 60 seconds. Check status or try Wake again.';
          });
          return;
        }
      }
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

  @override
  Widget build(BuildContext context) {
    final canRunLifecycleAction =
        !_busy && _status != null && _status!.state != OrcaHostState.missing;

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
          padding: const EdgeInsets.all(24),
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 420),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                _buildBody(context),
                if (_waking || _stopping) ...[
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
                          Expanded(
                            child: Text(
                              _waking
                                  ? 'Waking Orca Host...'
                                  : 'Stopping Orca Host...',
                            ),
                          ),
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
                const SizedBox(height: 20),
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
              ],
            ),
          ),
        ),
      ),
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
