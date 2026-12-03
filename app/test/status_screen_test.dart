import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:lifecycle_app/controller_client.dart';
import 'package:lifecycle_app/status_screen.dart';

class FakeControllerClient implements ControllerClient {
  FakeControllerClient(this._onFetch);

  final Future<HostStatus> Function() _onFetch;
  int fetchCount = 0;

  @override
  Future<HostStatus> fetchStatus() {
    fetchCount++;
    return _onFetch();
  }
}

Widget _wrap(ControllerClient client) {
  return MaterialApp(
    home: HostStatusScreen(client: client),
  );
}

void main() {
  testWidgets('shows loading indicator while querying Orca Host status', (tester) async {
    final completer = Completer<HostStatus>();
    final client = FakeControllerClient(() => completer.future);

    await tester.pumpWidget(_wrap(client));

    expect(find.byType(CircularProgressIndicator), findsOneWidget);
    expect(find.text('Checking Orca Host status...'), findsOneWidget);

    completer.complete(const HostStatus(state: OrcaHostState.stopped));
    await tester.pumpAndSettle();

    expect(find.byType(CircularProgressIndicator), findsNothing);
    expect(find.text('Stopped'), findsOneWidget);
  });

  testWidgets('displays all five Orca Host states with host ID', (tester) async {
    final cases = <(OrcaHostState, String, String)>[
      (
        OrcaHostState.stopped,
        'Stopped',
        'The Orca Host is stopped. Host State stays safe while stopped.',
      ),
      (
        OrcaHostState.starting,
        'Starting',
        'The Orca Host is starting. Wait until the status changes to Started.',
      ),
      (
        OrcaHostState.started,
        'Started',
        'The Orca Host is started. Open Orca Mobile to work.',
      ),
      (
        OrcaHostState.stopping,
        'Stopping',
        'The Orca Host is stopping. Wait until the status changes to Stopped.',
      ),
      (
        OrcaHostState.missing,
        'Missing',
        'The Orca Host is missing. Check the Installation or run Host Replacement.',
      ),
    ];

    for (final (state, label, description) in cases) {
      final client = FakeControllerClient(
        () async => HostStatus(state: state, hostId: 'host-abc'),
      );

      await tester.pumpWidget(
        MaterialApp(
          home: HostStatusScreen(
            key: ValueKey(state),
            client: client,
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text(label), findsOneWidget);
      expect(find.text(description), findsOneWidget);
      expect(find.text('Host ID: host-abc'), findsOneWidget);
    }
  });

  testWidgets('shows error state and recovers on Refresh', (tester) async {
    var shouldFail = true;
    final client = FakeControllerClient(() async {
      if (shouldFail) {
        throw const ControllerException('unauthorized', statusCode: 401);
      }
      return const HostStatus(state: OrcaHostState.started, hostId: 'host-1');
    });

    await tester.pumpWidget(_wrap(client));
    await tester.pumpAndSettle();

    expect(find.text('Could not load Orca Host status.'), findsOneWidget);
    expect(find.textContaining('401'), findsOneWidget);

    shouldFail = false;
    await tester.tap(find.widgetWithText(FilledButton, 'Refresh'));
    await tester.pumpAndSettle();

    expect(client.fetchCount, 2);
    expect(find.text('Started'), findsOneWidget);
    expect(find.text('Could not load Orca Host status.'), findsNothing);
  });

  testWidgets('refreshes status on Refresh button tap', (tester) async {
    var currentState = OrcaHostState.stopped;
    final client = FakeControllerClient(
      () async => HostStatus(state: currentState, hostId: 'host-9'),
    );

    await tester.pumpWidget(_wrap(client));
    await tester.pumpAndSettle();
    expect(find.text('Stopped'), findsOneWidget);

    currentState = OrcaHostState.started;
    await tester.tap(find.widgetWithText(FilledButton, 'Refresh'));
    await tester.pumpAndSettle();

    expect(client.fetchCount, 2);
    expect(find.text('Started'), findsOneWidget);
  });
}
