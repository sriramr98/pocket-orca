import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:lifecycle_app/controller_client.dart';

void main() {
  group('HttpControllerClient', () {
    test('sends bearer token to GET /status and parses all host states', () async {
      final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
      addTearDown(server.close);

      final requests = <HttpRequest>[];
      var nextState = 'stopped';

      server.listen((request) async {
        requests.add(request);
        request.response.headers.contentType = ContentType.json;
        request.response.write(jsonEncode({
          'status': nextState,
          'host_id': 'host-42',
        }));
        await request.response.close();
      });

      final client = HttpControllerClient(
        baseUrl: Uri.parse('http://127.0.0.1:${server.port}'),
        authToken: 'session-token-123',
      );
      addTearDown(client.close);

      final expected = {
        'stopped': OrcaHostState.stopped,
        'starting': OrcaHostState.starting,
        'started': OrcaHostState.started,
        'stopping': OrcaHostState.stopping,
        'missing': OrcaHostState.missing,
      };

      for (final entry in expected.entries) {
        nextState = entry.key;
        final status = await client.fetchStatus();
        expect(status.state, entry.value);
        expect(status.hostId, 'host-42');
      }

      expect(requests, hasLength(5));
      for (final req in requests) {
        expect(req.method, 'GET');
        expect(req.uri.path, '/status');
        expect(
          req.headers.value(HttpHeaders.authorizationHeader),
          'Bearer session-token-123',
        );
      }
    });

    test('throws ControllerException on HTTP error or invalid payload', () async {
      final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
      addTearDown(server.close);

      var statusCode = HttpStatus.unauthorized;
      var body = '{"error":"unauthorized"}';

      server.listen((request) async {
        request.response.statusCode = statusCode;
        request.response.headers.contentType = ContentType.json;
        request.response.write(body);
        await request.response.close();
      });

      final client = HttpControllerClient(
        baseUrl: Uri.parse('http://127.0.0.1:${server.port}'),
        authToken: 'bad-token',
      );
      addTearDown(client.close);

      await expectLater(
        client.fetchStatus(),
        throwsA(
          isA<ControllerException>().having((e) => e.statusCode, 'statusCode', 401),
        ),
      );

      statusCode = HttpStatus.ok;
      body = '{"status":"unknown"}';

      await expectLater(
        client.fetchStatus(),
        throwsA(isA<ControllerException>()),
      );
    });
  });
}
