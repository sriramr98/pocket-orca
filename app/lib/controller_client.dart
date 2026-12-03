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

/// Represents the Orca Host status returned by the Lifecycle Controller.
class HostStatus {
  const HostStatus({
    required this.state,
    this.hostId,
  });

  final OrcaHostState state;
  final String? hostId;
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

/// Defines the boundary between the Lifecycle App and the Lifecycle Controller.
abstract class ControllerClient {
  Future<HostStatus> fetchStatus();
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
  Future<HostStatus> fetchStatus() async {
    final uri = _endpointUri('status');
    try {
      final request = await _httpClient.getUrl(uri);
      request.headers.set(
        HttpHeaders.authorizationHeader,
        'Bearer $authToken',
      );
      request.headers.set(HttpHeaders.acceptHeader, 'application/json');

      final response = await request.close();
      final rawBody = await response.transform(utf8.decoder).join();

      if (response.statusCode != HttpStatus.ok) {
        throw ControllerException(
          _extractErrorMessage(rawBody) ?? 'Lifecycle Controller request failed.',
          statusCode: response.statusCode,
        );
      }

      final decoded = jsonDecode(rawBody);
      if (decoded is! Map<String, dynamic>) {
        throw const ControllerException('Invalid Lifecycle Controller response.');
      }

      final rawState = decoded['status'];
      if (rawState is! String || !_stateMap.containsKey(rawState)) {
        throw ControllerException('Unsupported Orca Host status: $rawState.');
      }

      final rawHostId = decoded['host_id'];
      return HostStatus(
        state: _stateMap[rawState]!,
        hostId: rawHostId is String && rawHostId.isNotEmpty ? rawHostId : null,
      );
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

  Uri _endpointUri(String segment) {
    final segments = [
      ...baseUrl.pathSegments.where((s) => s.isNotEmpty),
      segment,
    ];
    return baseUrl.replace(pathSegments: segments);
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

  /// Closes the underlying HTTP client.
  void close({bool force = false}) {
    _httpClient.close(force: force);
  }
}
