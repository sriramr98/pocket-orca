import 'package:flutter/material.dart';
import 'package:lifecycle_app/controller_client.dart';

/// Displays the current Orca Host status from the Lifecycle Controller.
class HostStatusScreen extends StatefulWidget {
  const HostStatusScreen({
    super.key,
    required this.client,
    this.onUnauthorized,
    this.onUnpair,
  });

  final ControllerClient client;
  final VoidCallback? onUnauthorized;
  final VoidCallback? onUnpair;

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
  HostStatus? _status;
  String? _errorMessage;

  @override
  void initState() {
    super.initState();
    _loadStatus();
  }

  Future<void> _loadStatus() async {
    setState(() {
      _loading = true;
      _errorMessage = null;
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
    } on ControllerException catch (e) {
      if (!mounted) {
        return;
      }
      if (e.statusCode == 401 && widget.onUnauthorized != null) {
        widget.onUnauthorized!();
        return;
      }
      setState(() {
        _errorMessage = e.toString();
        _loading = false;
      });
    } catch (e) {
      if (!mounted) {
        return;
      }
      setState(() {
        _errorMessage = e.toString();
        _loading = false;
      });
    }
  }

  @override
  Widget build(BuildContext context) {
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
        child: Padding(
          padding: const EdgeInsets.all(24),
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 420),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                _buildBody(context),
                const SizedBox(height: 20),
                FilledButton.icon(
                  onPressed: _loading ? null : _loadStatus,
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
