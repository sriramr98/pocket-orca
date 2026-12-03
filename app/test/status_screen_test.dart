import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:lifecycle_app/controller_client.dart';
import 'package:lifecycle_app/status_screen.dart';

class FakeControllerClient implements ControllerClient {
  FakeControllerClient(
    this._onFetch, {
    this.onWake,
    this.onStop,
  });

  final Future<HostStatus> Function() _onFetch;
  final Future<HostStatus> Function()? onWake;
  final Future<HostStatus> Function()? onStop;
  int fetchCount = 0;
  int wakeCount = 0;
  int stopCount = 0;

  @override
  Future<HostStatus> fetchStatus() {
    fetchCount++;
    return _onFetch();
  }

  @override
  Future<HostStatus> wake() async {
    wakeCount++;
    if (onWake != null) {
      return onWake!();
    }
    return const HostStatus(state: OrcaHostState.starting);
  }

  @override
  Future<HostStatus> stop() async {
    stopCount++;
    if (onStop != null) {
      return onStop!();
    }
    return const HostStatus(state: OrcaHostState.stopping);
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

  testWidgets('Wake polls GET /status and reminds user to open Orca Mobile when started',
      (tester) async {
    var pollNumber = 0;
    var currentTime = DateTime(2026, 1, 1, 12, 0, 0);

    final client = FakeControllerClient(
      () async {
        if (pollNumber == 0) {
          return const HostStatus(state: OrcaHostState.stopped, hostId: 'host-1');
        }
        if (pollNumber < 3) {
          return const HostStatus(state: OrcaHostState.starting, hostId: 'host-1');
        }
        return const HostStatus(state: OrcaHostState.started, hostId: 'host-1');
      },
      onWake: () async =>
          const HostStatus(state: OrcaHostState.starting, hostId: 'host-1'),
    );

    await tester.pumpWidget(
      MaterialApp(
        home: HostStatusScreen(
          client: client,
          wakePollInterval: const Duration(seconds: 2),
          wakeTimeout: const Duration(seconds: 60),
          now: () => currentTime,
          pollDelay: (duration) async {
            currentTime = currentTime.add(duration);
            pollNumber++;
          },
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('Stopped'), findsOneWidget);

    await tester.tap(find.widgetWithText(FilledButton, 'Wake'));
    await tester.pumpAndSettle();

    expect(client.wakeCount, 1);
    expect(client.fetchCount, 4); // 1 initial load + 3 polls
    expect(find.text('Started'), findsOneWidget);
    expect(
      find.text('The Orca Host is ready. Open Orca Mobile now.'),
      findsOneWidget,
    );
  });

  testWidgets('Wake shows clear error after 60-second polling timeout',
      (tester) async {
    var currentTime = DateTime(2026, 1, 1, 12, 0, 0);

    final client = FakeControllerClient(
      () async =>
          const HostStatus(state: OrcaHostState.starting, hostId: 'host-1'),
      onWake: () async =>
          const HostStatus(state: OrcaHostState.starting, hostId: 'host-1'),
    );

    await tester.pumpWidget(
      MaterialApp(
        home: HostStatusScreen(
          client: client,
          wakePollInterval: const Duration(seconds: 3),
          wakeTimeout: const Duration(seconds: 60),
          now: () => currentTime,
          pollDelay: (duration) async {
            currentTime = currentTime.add(duration);
          },
        ),
      ),
    );
    await tester.pumpAndSettle();

    await tester.tap(find.widgetWithText(FilledButton, 'Wake'));
    await tester.pumpAndSettle();

    expect(client.wakeCount, 1);
    expect(client.fetchCount, 21); // 1 initial load + 20 polls * 3s = 60s
    expect(
      find.text(
        'The Orca Host did not start within 60 seconds. Check status or try Wake again.',
      ),
      findsOneWidget,
    );
  });

  testWidgets('Wake and polling trigger onUnauthorized on 401', (tester) async {
    var unauthorizedCalls = 0;
    var failDuringPoll = false;

    final client = FakeControllerClient(
      () async {
        if (failDuringPoll) {
          throw const ControllerException('unauthorized', statusCode: 401);
        }
        return const HostStatus(state: OrcaHostState.stopped, hostId: 'host-1');
      },
      onWake: () async {
        throw const ControllerException('unauthorized', statusCode: 401);
      },
    );

    await tester.pumpWidget(
      MaterialApp(
        home: HostStatusScreen(
          client: client,
          onUnauthorized: () => unauthorizedCalls++,
        ),
      ),
    );
    await tester.pumpAndSettle();

    await tester.tap(find.widgetWithText(FilledButton, 'Wake'));
    await tester.pumpAndSettle();
    expect(unauthorizedCalls, 1);

    // Also verify 401 during polling triggers onUnauthorized.
    final pollClient = FakeControllerClient(
      () async {
        if (failDuringPoll) {
          throw const ControllerException('unauthorized', statusCode: 401);
        }
        failDuringPoll = true;
        return const HostStatus(state: OrcaHostState.stopped, hostId: 'host-1');
      },
      onWake: () async =>
          const HostStatus(state: OrcaHostState.starting, hostId: 'host-1'),
    );

    await tester.pumpWidget(
      MaterialApp(
        home: HostStatusScreen(
          key: const ValueKey('poll-401'),
          client: pollClient,
          pollDelay: (_) async {},
          onUnauthorized: () => unauthorizedCalls++,
        ),
      ),
    );
    await tester.pumpAndSettle();

    await tester.tap(find.widgetWithText(FilledButton, 'Wake'));
    await tester.pumpAndSettle();
    expect(unauthorizedCalls, 2);
  });

  testWidgets('Stop shows confirmation warning and calls stop only when confirmed',
      (tester) async {
    final client = FakeControllerClient(
      () async =>
          const HostStatus(state: OrcaHostState.started, hostId: 'host-1'),
      onStop: () async =>
          const HostStatus(state: OrcaHostState.stopping, hostId: 'host-1'),
    );

    await tester.pumpWidget(_wrap(client));
    await tester.pumpAndSettle();

    // Tap Stop, then cancel.
    await tester.tap(find.widgetWithText(OutlinedButton, 'Stop'));
    await tester.pumpAndSettle();

    expect(find.text('Stop Orca Host?'), findsOneWidget);
    expect(
      find.text(
        'Running agents and terminals end when the Orca Host stops. Your Host State stays safe.',
      ),
      findsOneWidget,
    );

    await tester.tap(find.widgetWithText(TextButton, 'Cancel'));
    await tester.pumpAndSettle();

    expect(client.stopCount, 0);
    expect(find.text('Started'), findsOneWidget);

    // Tap Stop, then confirm.
    await tester.tap(find.widgetWithText(OutlinedButton, 'Stop'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(FilledButton, 'Confirm Stop'));
    await tester.pumpAndSettle();

    expect(client.stopCount, 1);
    expect(find.text('Stopping'), findsOneWidget);
  });

  testWidgets('Stop triggers onUnauthorized on 401 and displays non-401 errors',
      (tester) async {
    var unauthorizedCalls = 0;
    var throw401 = false;

    final client = FakeControllerClient(
      () async =>
          const HostStatus(state: OrcaHostState.started, hostId: 'host-1'),
      onStop: () async {
        if (throw401) {
          throw const ControllerException('unauthorized', statusCode: 401);
        }
        throw const ControllerException('failed to stop orca host', statusCode: 502);
      },
    );

    await tester.pumpWidget(
      MaterialApp(
        home: HostStatusScreen(
          client: client,
          onUnauthorized: () => unauthorizedCalls++,
        ),
      ),
    );
    await tester.pumpAndSettle();

    await tester.tap(find.widgetWithText(OutlinedButton, 'Stop'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(FilledButton, 'Confirm Stop'));
    await tester.pumpAndSettle();

    expect(unauthorizedCalls, 0);
    expect(find.text('HTTP 502: failed to stop orca host'), findsOneWidget);

    throw401 = true;
    await tester.tap(find.widgetWithText(OutlinedButton, 'Stop'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(FilledButton, 'Confirm Stop'));
    await tester.pumpAndSettle();

    expect(unauthorizedCalls, 1);
  });
}
