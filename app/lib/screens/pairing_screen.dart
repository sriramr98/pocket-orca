import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:lifecycle_app/services/controller_client.dart';
import 'package:mobile_scanner/mobile_scanner.dart';

/// Builds a QR scanner widget that calls [onCodeDetected] with raw QR text.
typedef QrScannerBuilder = Widget Function(
  BuildContext context,
  ValueChanged<String> onCodeDetected,
);

/// Onboards the Lifecycle App via Controller Pairing QR scan or manual entry.
class ControllerPairingScreen extends StatefulWidget {
  const ControllerPairingScreen({
    super.key,
    required this.pairingClient,
    required this.onPaired,
    this.noticeMessage,
    this.scannerBuilder,
  });

  final ControllerPairingClient pairingClient;
  final Future<void> Function(PairingCredentials credentials) onPaired;
  final String? noticeMessage;
  final QrScannerBuilder? scannerBuilder;

  @override
  State<ControllerPairingScreen> createState() =>
      _ControllerPairingScreenState();
}

class _ControllerPairingScreenState extends State<ControllerPairingScreen> {
  final _formKey = GlobalKey<FormState>();
  final _urlController = TextEditingController();
  final _codeController = TextEditingController();

  bool _scannerOpen = false;
  bool _submitting = false;
  String? _errorMessage;

  @override
  void dispose() {
    _urlController.dispose();
    _codeController.dispose();
    super.dispose();
  }

  Future<void> _submitForm() async {
    if (_submitting) {
      return;
    }
    if (!_formKey.currentState!.validate()) {
      return;
    }

    final controllerUrl = validateControllerUrl(_urlController.text);
    await _pair(controllerUrl, _codeController.text.trim());
  }

  Future<void> _pastePairingLink() async {
    if (_submitting) {
      return;
    }
    final data = await Clipboard.getData(Clipboard.kTextPlain);
    final raw = data?.text?.trim() ?? '';
    if (raw.isEmpty) {
      setState(() {
        _errorMessage = 'Clipboard is empty. Copy a Controller Pairing link first.';
      });
      return;
    }
    await _handleQrDetected(raw);
  }

  Future<void> _handleQrDetected(String rawValue) async {
    if (_submitting) {
      return;
    }

    PairingPayload payload;
    try {
      payload = parseControllerPairingPayload(rawValue);
    } on FormatException {
      setState(() {
        _errorMessage =
            'The QR code is not a valid Controller Pairing payload.';
      });
      return;
    }

    _urlController.text = payload.controllerUrl.toString();
    _codeController.text = payload.pairingCode;
    await _pair(payload.controllerUrl, payload.pairingCode);
  }

  Future<void> _pair(Uri controllerUrl, String pairingCode) async {
    setState(() {
      _submitting = true;
      _errorMessage = null;
    });

    try {
      final credentials = await widget.pairingClient.pair(
        controllerUrl: controllerUrl,
        pairingCode: pairingCode,
      );
      await widget.onPaired(credentials);
    } catch (e) {
      if (!mounted) {
        return;
      }
      setState(() {
        _errorMessage = e.toString();
        _submitting = false;
      });
    }
  }

  Widget _buildScanner(BuildContext context) {
    final builder = widget.scannerBuilder;
    if (builder != null) {
      return builder(context, _handleQrDetected);
    }

    return SizedBox(
      height: 240,
      child: ClipRRect(
        borderRadius: BorderRadius.circular(12),
        child: MobileScanner(
          onDetect: (capture) {
            for (final barcode in capture.barcodes) {
              final raw = barcode.rawValue;
              if (raw != null && raw.isNotEmpty) {
                _handleQrDetected(raw);
                break;
              }
            }
          },
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      appBar: AppBar(
        title: const Text('Controller Pairing'),
      ),
      body: Center(
        child: SingleChildScrollView(
          padding: const EdgeInsets.all(24),
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 420),
            child: Form(
              key: _formKey,
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                mainAxisSize: MainAxisSize.min,
                children: [
                  if (widget.noticeMessage != null) ...[
                    Card(
                      color: Theme.of(context).colorScheme.errorContainer,
                      child: Padding(
                        padding: const EdgeInsets.all(12),
                        child: Text(widget.noticeMessage!),
                      ),
                    ),
                    const SizedBox(height: 16),
                  ],
                  const Text(
                    'Scan the Controller Pairing QR code, paste a pairing link from `orca-host pair`, or enter the URL and code.',
                  ),
                  const SizedBox(height: 16),
                  OutlinedButton.icon(
                    onPressed: _submitting ? null : _pastePairingLink,
                    icon: const Icon(Icons.link),
                    label: const Text('Paste Pairing Link'),
                  ),
                  const SizedBox(height: 12),
                  OutlinedButton.icon(
                    onPressed: _submitting
                        ? null
                        : () {
                            setState(() {
                              _scannerOpen = !_scannerOpen;
                              _errorMessage = null;
                            });
                          },
                    icon: Icon(
                      _scannerOpen ? Icons.close : Icons.qr_code_scanner,
                    ),
                    label: Text(
                      _scannerOpen ? 'Close Scanner' : 'Scan QR Code',
                    ),
                  ),
                  if (_scannerOpen) ...[
                    const SizedBox(height: 16),
                    _buildScanner(context),
                  ],
                  const SizedBox(height: 20),
                  TextFormField(
                    controller: _urlController,
                    enabled: !_submitting,
                    keyboardType: TextInputType.url,
                    decoration: const InputDecoration(
                      labelText: 'Lifecycle Controller URL',
                      hintText: 'https://controller.fly.dev',
                      border: OutlineInputBorder(),
                    ),
                    validator: (value) {
                      final trimmed = value?.trim() ?? '';
                      if (trimmed.isEmpty) {
                        return 'Enter the Lifecycle Controller URL.';
                      }
                      try {
                        validateControllerUrl(trimmed);
                      } on FormatException catch (e) {
                        return e.message;
                      }
                      return null;
                    },
                  ),
                  const SizedBox(height: 16),
                  TextFormField(
                    controller: _codeController,
                    enabled: !_submitting,
                    decoration: const InputDecoration(
                      labelText: 'Controller Pairing Code',
                      border: OutlineInputBorder(),
                    ),
                    validator: (value) {
                      if (value == null || value.trim().isEmpty) {
                        return 'Enter the Controller Pairing code.';
                      }
                      return null;
                    },
                  ),
                  if (_errorMessage != null) ...[
                    const SizedBox(height: 16),
                    Text(
                      _errorMessage!,
                      style: TextStyle(
                        color: Theme.of(context).colorScheme.error,
                      ),
                    ),
                  ],
                  const SizedBox(height: 20),
                  FilledButton(
                    onPressed: _submitting ? null : _submitForm,
                    child: _submitting
                        ? const SizedBox(
                            height: 20,
                            width: 20,
                            child: CircularProgressIndicator(strokeWidth: 2),
                          )
                        : const Text('Controller Pairing'),
                  ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }
}
