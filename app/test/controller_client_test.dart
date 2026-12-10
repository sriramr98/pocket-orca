import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:lifecycle_app/services/controller_client.dart';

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

    test('sends bearer token to POST /wake and POST /stop', () async {
      final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
      addTearDown(server.close);

      final recorded = <(String, String, String?)>[];
      server.listen((request) async {
        recorded.add((
          request.method,
          request.uri.path,
          request.headers.value(HttpHeaders.authorizationHeader),
        ));
        request.response.headers.contentType = ContentType.json;
        if (request.uri.path == '/wake') {
          request.response.write(jsonEncode({
            'status': 'starting',
            'host_id': 'host-42',
          }));
        } else {
          request.response.write(jsonEncode({
            'status': 'stopping',
            'host_id': 'host-42',
          }));
        }
        await request.response.close();
      });

      final client = HttpControllerClient(
        baseUrl: Uri.parse('http://127.0.0.1:${server.port}'),
        authToken: 'session-token-123',
      );
      addTearDown(client.close);

      final wakeStatus = await client.wake();
      expect(wakeStatus.state, OrcaHostState.starting);
      expect(wakeStatus.hostId, 'host-42');

      final stopStatus = await client.stop();
      expect(stopStatus.state, OrcaHostState.stopping);
      expect(stopStatus.hostId, 'host-42');

      expect(recorded, [
        ('POST', '/wake', 'Bearer session-token-123'),
        ('POST', '/stop', 'Bearer session-token-123'),
      ]);
    });

    test('wake and stop throw ControllerException on 401 and provider errors',
        () async {
      final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
      addTearDown(server.close);

      var statusCode = HttpStatus.unauthorized;
      var errorBody = '{"error":"unauthorized"}';

      server.listen((request) async {
        request.response.statusCode = statusCode;
        request.response.headers.contentType = ContentType.json;
        request.response.write(errorBody);
        await request.response.close();
      });

      final client = HttpControllerClient(
        baseUrl: Uri.parse('http://127.0.0.1:${server.port}'),
        authToken: 'bad-token',
      );
      addTearDown(client.close);

      await expectLater(
        client.wake(),
        throwsA(
          isA<ControllerException>().having((e) => e.statusCode, 'statusCode', 401),
        ),
      );

      statusCode = HttpStatus.badGateway;
      errorBody = '{"error":"failed to stop orca host"}';
      await expectLater(
        client.stop(),
        throwsA(
          isA<ControllerException>().having((e) => e.statusCode, 'statusCode', 502),
        ),
      );
    });

    test('parses pending_replacement and volume_id from GET /status', () async {
      final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
      addTearDown(server.close);

      server.listen((request) async {
        request.response.headers.contentType = ContentType.json;
        request.response.write(jsonEncode({
          'status': 'started',
          'host_id': 'mach-new',
          'volume_id': 'vol-new',
          'pending_replacement': {
            'host_id': 'mach-old',
            'volume_id': 'vol-old',
          },
        }));
        await request.response.close();
      });

      final client = HttpControllerClient(
        baseUrl: Uri.parse('http://127.0.0.1:${server.port}'),
        authToken: 'session-token-123',
      );
      addTearDown(client.close);

      final status = await client.fetchStatus();
      expect(status.state, OrcaHostState.started);
      expect(status.hostId, 'mach-new');
      expect(status.volumeId, 'vol-new');
      expect(status.pendingReplacement?.hostId, 'mach-old');
      expect(status.pendingReplacement?.volumeId, 'vol-old');
    });

    test('lists snapshots, creates snapshot, replaces host, and deletes old host',
        () async {
      final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
      addTearDown(server.close);

      final recorded = <(String, String, String?, String)>[];
      server.listen((request) async {
        final rawBody = await utf8.decoder.bind(request).join();
        recorded.add((
          request.method,
          request.uri.path,
          request.headers.value(HttpHeaders.authorizationHeader),
          rawBody,
        ));
        request.response.headers.contentType = ContentType.json;
        if (request.method == 'GET' && request.uri.path == '/snapshots') {
          request.response.write(jsonEncode({
            'volume_id': 'vol-1',
            'snapshots': [
              {
                'id': 'vs_1',
                'status': 'created',
                'size_bytes': 1024,
                'created_at': '2026-12-03T05:00:00Z',
              },
            ],
          }));
        } else if (request.method == 'POST' && request.uri.path == '/snapshots') {
          request.response.write(jsonEncode({
            'snapshot': {
              'id': 'vs_new',
              'status': 'waiting',
              'size_bytes': 2048,
              'created_at': '2026-12-03T05:05:00Z',
            },
          }));
        } else if (request.method == 'POST' && request.uri.path == '/replace') {
          request.response.write(jsonEncode({
            'host_id': 'mach-2',
            'volume_id': 'vol-2',
            'pending_replacement': {
              'host_id': 'mach-1',
              'volume_id': 'vol-1',
            },
          }));
        } else if (request.method == 'DELETE' &&
            request.uri.path == '/replace/old') {
          request.response.write(jsonEncode({
            'deleted_host_id': 'mach-1',
            'deleted_volume_id': 'vol-1',
          }));
        } else {
          request.response.statusCode = HttpStatus.notFound;
        }
        await request.response.close();
      });

      final client = HttpControllerClient(
        baseUrl: Uri.parse('http://127.0.0.1:${server.port}'),
        authToken: 'session-token-123',
      );
      addTearDown(client.close);

      final snapshots = await client.listSnapshots();
      expect(snapshots, hasLength(1));
      expect(snapshots.first.id, 'vs_1');
      expect(snapshots.first.status, 'created');
      expect(snapshots.first.sizeBytes, 1024);

      final created = await client.createSnapshot();
      expect(created.id, 'vs_new');
      expect(created.status, 'waiting');

      final replaced = await client.replaceHost('vs_1');
      expect(replaced.hostId, 'mach-2');
      expect(replaced.volumeId, 'vol-2');
      expect(replaced.pendingReplacement?.hostId, 'mach-1');
      expect(replaced.pendingReplacement?.volumeId, 'vol-1');

      await client.confirmDeleteReplaced();

      expect(recorded, [
        ('GET', '/snapshots', 'Bearer session-token-123', ''),
        ('POST', '/snapshots', 'Bearer session-token-123', ''),
        (
          'POST',
          '/replace',
          'Bearer session-token-123',
          '{"snapshot_id":"vs_1"}',
        ),
        ('DELETE', '/replace/old', 'Bearer session-token-123', ''),
      ]);
    });
  });

  group('HttpControllerPairingClient', () {
    test('posts pairing code to POST /pair and returns credentials', () async {
      final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
      addTearDown(server.close);

      late String receivedMethod;
      late String receivedPath;
      late String? receivedAuth;
      late Map<String, dynamic> receivedBody;

      server.listen((request) async {
        receivedMethod = request.method;
        receivedPath = request.uri.path;
        receivedAuth = request.headers.value(HttpHeaders.authorizationHeader);
        final raw = await utf8.decoder.bind(request).join();
        receivedBody = jsonDecode(raw) as Map<String, dynamic>;

        request.response.headers.contentType = ContentType.json;
        request.response.write(jsonEncode({
          'token': 'new-session-token',
          'host_id': 'mach-1',
        }));
        await request.response.close();
      });

      final pairingClient = HttpControllerPairingClient();
      addTearDown(pairingClient.close);

      final baseUrl = Uri.parse('http://127.0.0.1:${server.port}');
      final creds = await pairingClient.pair(
        controllerUrl: baseUrl,
        pairingCode: 'one-time-code',
      );

      expect(receivedMethod, 'POST');
      expect(receivedPath, '/pair');
      expect(receivedAuth, isNull);
      expect(receivedBody['code'], 'one-time-code');
      expect(creds.controllerUrl, baseUrl);
      expect(creds.authToken, 'new-session-token');
    });

    test('throws ControllerException on rejected pairing code or bad response', () async {
      final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
      addTearDown(server.close);

      var statusCode = HttpStatus.unauthorized;
      var body = '{"error":"invalid controller pairing code"}';

      server.listen((request) async {
        request.response.statusCode = statusCode;
        request.response.headers.contentType = ContentType.json;
        request.response.write(body);
        await request.response.close();
      });

      final pairingClient = HttpControllerPairingClient();
      addTearDown(pairingClient.close);

      final baseUrl = Uri.parse('http://127.0.0.1:${server.port}');

      await expectLater(
        pairingClient.pair(controllerUrl: baseUrl, pairingCode: 'used-code'),
        throwsA(
          isA<ControllerException>().having((e) => e.statusCode, 'statusCode', 401),
        ),
      );

      statusCode = HttpStatus.ok;
      body = '{"token":""}';
      await expectLater(
        pairingClient.pair(controllerUrl: baseUrl, pairingCode: 'code'),
        throwsA(isA<ControllerException>()),
      );
    });
  });

  group('parseControllerPairingPayload', () {
    test('parses JSON and custom-scheme QR payloads', () {
      final jsonPayload = parseControllerPairingPayload(
        '{"url":"https://ctrl.fly.dev","code":"secret-1"}',
      );
      expect(jsonPayload.controllerUrl, Uri.parse('https://ctrl.fly.dev'));
      expect(jsonPayload.pairingCode, 'secret-1');

      final uriPayload = parseControllerPairingPayload(
        'orca-lifecycle://pair?url=https%3A%2F%2Fctrl.fly.dev&code=secret-2',
      );
      expect(uriPayload.controllerUrl, Uri.parse('https://ctrl.fly.dev'));
      expect(uriPayload.pairingCode, 'secret-2');
    });

    test('rejects invalid QR payloads and non-http URLs', () {
      expect(
        () => parseControllerPairingPayload('not-valid'),
        throwsFormatException,
      );
      expect(
        () => parseControllerPairingPayload('{"url":"ftp://ctrl.fly.dev","code":"a"}'),
        throwsFormatException,
      );
      expect(
        () => parseControllerPairingPayload('{"url":"https://ctrl.fly.dev","code":""}'),
        throwsFormatException,
      );
    });
  });
}
