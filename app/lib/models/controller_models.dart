import 'dart:convert';

/// Normalized lifecycle states for an Orca Host.
enum OrcaHostState {
  stopped,
  starting,
  started,
  stopping,
  missing,
}

/// Identifies replaced Orca Host resources waiting for deletion confirmation.
class PendingReplacement {
  const PendingReplacement({
    this.hostId,
    this.volumeId,
  });

  final String? hostId;
  final String? volumeId;
}

/// Represents the Orca Host status returned by the Lifecycle Controller.
class HostStatus {
  const HostStatus({
    required this.state,
    this.hostId,
    this.volumeId,
    this.hostApp,
    this.region,
    this.pendingReplacement,
  });

  final OrcaHostState state;
  final String? hostId;
  final String? volumeId;
  final String? hostApp;
  final String? region;
  final PendingReplacement? pendingReplacement;
}

/// Represents a Host State snapshot returned by the Lifecycle Controller.
class VolumeSnapshot {
  const VolumeSnapshot({
    required this.id,
    required this.status,
    this.sizeBytes,
    this.createdAt,
  });

  final String id;
  final String status;
  final int? sizeBytes;
  final DateTime? createdAt;
}

/// Represents the new and pending old resources returned by POST /replace.
class HostReplacementResult {
  const HostReplacementResult({
    required this.hostId,
    required this.volumeId,
    this.pendingReplacement,
  });

  final String hostId;
  final String volumeId;
  final PendingReplacement? pendingReplacement;
}

/// Represents the Orca Relay sign-in status on the Orca Host.
class RelayStatus {
  const RelayStatus({required this.signedIn});

  final bool signedIn;
}

/// Represents a short-lived Orca Pairing URL for Orca Mobile.
class MobilePairingOffer {
  const MobilePairingOffer({required this.pairingUrl});

  final String pairingUrl;
}

/// Reports a failed request to the Lifecycle Controller.
class ControllerException implements Exception {
  const ControllerException(this.message, {this.statusCode});

  final String message;
  final int? statusCode;

  @override
  String toString() =>
      statusCode == null ? message : 'HTTP $statusCode: $message';
}

/// Stores the Lifecycle Controller URL and active bearer token.
class PairingCredentials {
  const PairingCredentials({
    required this.controllerUrl,
    required this.authToken,
  });

  final Uri controllerUrl;
  final String authToken;
}

/// Holds the Lifecycle Controller URL and one-time code from a Controller Pairing payload.
class PairingPayload {
  const PairingPayload({
    required this.controllerUrl,
    required this.pairingCode,
  });

  final Uri controllerUrl;
  final String pairingCode;
}

/// Parses a QR code or deep link payload for Controller Pairing.
PairingPayload parseControllerPairingPayload(String raw) {
  final trimmed = raw.trim();
  if (trimmed.isEmpty) {
    throw const FormatException('Controller Pairing payload is empty.');
  }

  String? rawUrl;
  String? rawCode;

  if (trimmed.startsWith('{')) {
    final decoded = jsonDecode(trimmed);
    if (decoded is! Map<String, dynamic>) {
      throw const FormatException('Invalid Controller Pairing JSON payload.');
    }
    rawUrl = decoded['url'] as String?;
    rawCode = decoded['code'] as String?;
  } else {
    final uri = Uri.tryParse(trimmed);
    if (uri == null) {
      throw const FormatException('Invalid Controller Pairing URI.');
    }
    rawUrl = uri.queryParameters['url'];
    rawCode = uri.queryParameters['code'];
  }

  final normalizedUrl = validateControllerUrl(rawUrl ?? '');
  final code = (rawCode ?? '').trim();
  if (code.isEmpty) {
    throw const FormatException('Controller Pairing code is missing.');
  }

  return PairingPayload(controllerUrl: normalizedUrl, pairingCode: code);
}

/// Validates and normalizes a Lifecycle Controller URL.
Uri validateControllerUrl(String rawUrl) {
  final trimmed = rawUrl.trim();
  final uri = Uri.tryParse(trimmed);
  if (uri == null ||
      (uri.scheme != 'http' && uri.scheme != 'https') ||
      uri.host.isEmpty) {
    throw const FormatException('Enter a valid http or https URL.');
  }
  return uri;
}
