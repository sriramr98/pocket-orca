import 'dart:convert';
import 'dart:io';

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
    this.pendingReplacement,
  });

  final OrcaHostState state;
  final String? hostId;
  final String? volumeId;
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

/// Parses a QR code payload for Controller Pairing.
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

/// Exchanges a one-time Controller Pairing code with the Lifecycle Controller.
abstract class ControllerPairingClient {
  Future<PairingCredentials> pair({
    required Uri controllerUrl,
    required String pairingCode,
  });
}

/// Defines the boundary between the Lifecycle App and the Lifecycle Controller.
abstract class ControllerClient {
  Future<HostStatus> fetchStatus();
  Future<HostStatus> wake();
  Future<HostStatus> stop();
  Future<List<VolumeSnapshot>> listSnapshots();
  Future<VolumeSnapshot> createSnapshot();
  Future<HostReplacementResult> replaceHost(String snapshotId);
  Future<void> confirmDeleteReplaced();
  Future<RelayStatus> fetchRelayStatus();
  Future<MobilePairingOffer> createMobilePairing();
}

/// Calls POST /pair on the Lifecycle Controller using dart:io HttpClient.
class HttpControllerPairingClient implements ControllerPairingClient {
  HttpControllerPairingClient({HttpClient? httpClient})
      : _httpClient = httpClient ?? HttpClient();

  final HttpClient _httpClient;

  @override
  Future<PairingCredentials> pair({
    required Uri controllerUrl,
    required String pairingCode,
  }) async {
    final uri = _buildEndpointUri(controllerUrl, 'pair');
    final decoded = await _sendJsonRequest(
      httpClient: _httpClient,
      method: 'POST',
      uri: uri,
      body: <String, dynamic>{'code': pairingCode.trim()},
    );

    final rawToken = decoded['token'];
    if (rawToken is! String || rawToken.isEmpty) {
      throw const ControllerException(
        'Invalid Controller Pairing response.',
      );
    }

    return PairingCredentials(
      controllerUrl: controllerUrl,
      authToken: rawToken,
    );
  }

  /// Closes the underlying HTTP client.
  void close({bool force = false}) {
    _httpClient.close(force: force);
  }
}

/// Calls the Lifecycle Controller HTTP API using dart:io HttpClient.
class HttpControllerClient implements ControllerClient {
  HttpControllerClient({
    required this.baseUrl,
    required this.authToken,
    HttpClient? httpClient,
  }) : _httpClient = httpClient ?? HttpClient();

  final Uri baseUrl;
  final String authToken;
  final HttpClient _httpClient;

  static const _stateMap = <String, OrcaHostState>{
    'stopped': OrcaHostState.stopped,
    'starting': OrcaHostState.starting,
    'started': OrcaHostState.started,
    'stopping': OrcaHostState.stopping,
    'missing': OrcaHostState.missing,
  };

  @override
  Future<HostStatus> fetchStatus() => _requestHostStatus('GET', 'status');

  @override
  Future<HostStatus> wake() => _requestHostStatus('POST', 'wake');

  @override
  Future<HostStatus> stop() => _requestHostStatus('POST', 'stop');

  @override
  Future<List<VolumeSnapshot>> listSnapshots() async {
    final uri = _buildEndpointUri(baseUrl, 'snapshots');
    final decoded = await _sendJsonRequest(
      httpClient: _httpClient,
      method: 'GET',
      uri: uri,
      authToken: authToken,
    );
    final rawList = decoded['snapshots'];
    if (rawList is! List) {
      throw const ControllerException('Invalid snapshots response.');
    }
    return rawList.map(_parseSnapshot).toList(growable: false);
  }

  @override
  Future<VolumeSnapshot> createSnapshot() async {
    final uri = _buildEndpointUri(baseUrl, 'snapshots');
    final decoded = await _sendJsonRequest(
      httpClient: _httpClient,
      method: 'POST',
      uri: uri,
      authToken: authToken,
    );
    return _parseSnapshot(decoded['snapshot']);
  }

  @override
  Future<HostReplacementResult> replaceHost(String snapshotId) async {
    final uri = _buildEndpointUri(baseUrl, 'replace');
    final decoded = await _sendJsonRequest(
      httpClient: _httpClient,
      method: 'POST',
      uri: uri,
      authToken: authToken,
      body: <String, dynamic>{'snapshot_id': snapshotId},
    );
    final rawHostId = decoded['host_id'];
    final rawVolumeId = decoded['volume_id'];
    if (rawHostId is! String ||
        rawHostId.isEmpty ||
        rawVolumeId is! String ||
        rawVolumeId.isEmpty) {
      throw const ControllerException('Invalid host replacement response.');
    }
    return HostReplacementResult(
      hostId: rawHostId,
      volumeId: rawVolumeId,
      pendingReplacement: _parsePendingReplacement(decoded['pending_replacement']),
    );
  }

  @override
  Future<void> confirmDeleteReplaced() async {
    final uri = _buildEndpointUri(baseUrl, 'replace/old');
    await _sendJsonRequest(
      httpClient: _httpClient,
      method: 'DELETE',
      uri: uri,
      authToken: authToken,
    );
  }

  @override
  Future<RelayStatus> fetchRelayStatus() async {
    final uri = _buildEndpointUri(baseUrl, 'host/relay');
    final decoded = await _sendJsonRequest(
      httpClient: _httpClient,
      method: 'GET',
      uri: uri,
      authToken: authToken,
    );
    return RelayStatus(signedIn: decoded['signed_in'] == true);
  }

  @override
  Future<MobilePairingOffer> createMobilePairing() async {
    final uri = _buildEndpointUri(baseUrl, 'host/pair');
    final decoded = await _sendJsonRequest(
      httpClient: _httpClient,
      method: 'POST',
      uri: uri,
      authToken: authToken,
    );
    final url = decoded['pairing_url'];
    if (url is! String || url.isEmpty) {
      throw const ControllerException('Invalid Orca Pairing response.');
    }
    return MobilePairingOffer(pairingUrl: url);
  }

  Future<HostStatus> _requestHostStatus(String method, String segment) async {
    final uri = _buildEndpointUri(baseUrl, segment);
    final decoded = await _sendJsonRequest(
      httpClient: _httpClient,
      method: method,
      uri: uri,
      authToken: authToken,
    );

    final rawState = decoded['status'];
    if (rawState is! String || !_stateMap.containsKey(rawState)) {
      throw ControllerException('Unsupported Orca Host status: $rawState.');
    }

    final rawHostId = decoded['host_id'];
    final rawVolumeId = decoded['volume_id'];
    return HostStatus(
      state: _stateMap[rawState]!,
      hostId: rawHostId is String && rawHostId.isNotEmpty ? rawHostId : null,
      volumeId:
          rawVolumeId is String && rawVolumeId.isNotEmpty ? rawVolumeId : null,
      pendingReplacement:
          _parsePendingReplacement(decoded['pending_replacement']),
    );
  }

  /// Closes the underlying HTTP client.
  void close({bool force = false}) {
    _httpClient.close(force: force);
  }
}

VolumeSnapshot _parseSnapshot(Object? raw) {
  if (raw is! Map<String, dynamic>) {
    throw const ControllerException('Invalid snapshot item.');
  }
  final id = raw['id'];
  final status = raw['status'];
  if (id is! String || id.isEmpty || status is! String || status.isEmpty) {
    throw const ControllerException('Invalid snapshot fields.');
  }
  final sizeBytes = raw['size_bytes'];
  final createdAtRaw = raw['created_at'];
  DateTime? createdAt;
  if (createdAtRaw is String && createdAtRaw.isNotEmpty) {
    createdAt = DateTime.tryParse(createdAtRaw);
  }
  return VolumeSnapshot(
    id: id,
    status: status,
    sizeBytes: sizeBytes is int ? sizeBytes : (sizeBytes is num ? sizeBytes.toInt() : null),
    createdAt: createdAt,
  );
}

PendingReplacement? _parsePendingReplacement(Object? raw) {
  if (raw is! Map<String, dynamic>) {
    return null;
  }
  final hostId = raw['host_id'];
  final volumeId = raw['volume_id'];
  final normalizedHost =
      hostId is String && hostId.isNotEmpty ? hostId : null;
  final normalizedVolume =
      volumeId is String && volumeId.isNotEmpty ? volumeId : null;
  if (normalizedHost == null && normalizedVolume == null) {
    return null;
  }
  return PendingReplacement(
    hostId: normalizedHost,
    volumeId: normalizedVolume,
  );
}

Uri _buildEndpointUri(Uri baseUrl, String segment) {
  final extraSegments = segment.split('/').where((s) => s.isNotEmpty);
  final segments = [
    ...baseUrl.pathSegments.where((s) => s.isNotEmpty),
    ...extraSegments,
  ];
  return baseUrl.replace(pathSegments: segments);
}

Future<Map<String, dynamic>> _sendJsonRequest({
  required HttpClient httpClient,
  required String method,
  required Uri uri,
  String? authToken,
  Map<String, dynamic>? body,
}) async {
  try {
    final request = await httpClient.openUrl(method, uri);
    if (authToken != null) {
      request.headers.set(
        HttpHeaders.authorizationHeader,
        'Bearer $authToken',
      );
    }
    request.headers.set(HttpHeaders.acceptHeader, 'application/json');
    if (body != null) {
      request.headers.contentType = ContentType.json;
      request.write(jsonEncode(body));
    }

    final response = await request.close();
    final rawBody = await response.transform(utf8.decoder).join();

    if (response.statusCode < HttpStatus.ok ||
        response.statusCode >= HttpStatus.multipleChoices) {
      throw ControllerException(
        _extractErrorMessage(rawBody) ?? 'Lifecycle Controller request failed.',
        statusCode: response.statusCode,
      );
    }

    final decoded = jsonDecode(rawBody);
    if (decoded is! Map<String, dynamic>) {
      throw const ControllerException('Invalid Lifecycle Controller response.');
    }
    return decoded;
  } on ControllerException {
    rethrow;
  } on SocketException catch (e) {
    throw ControllerException('Network error: ${e.message}');
  } on FormatException {
    throw const ControllerException('Invalid JSON from Lifecycle Controller.');
  } catch (e) {
    throw ControllerException('Request failed: $e');
  }
}

String? _extractErrorMessage(String rawBody) {
  if (rawBody.trim().isEmpty) {
    return null;
  }
  try {
    final decoded = jsonDecode(rawBody);
    if (decoded is Map<String, dynamic> && decoded['error'] is String) {
      return decoded['error'] as String;
    }
  } catch (_) {
    // Ignore malformed error JSON and fall back to default message.
  }
  return null;
}
