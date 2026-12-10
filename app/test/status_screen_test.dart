import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:lifecycle_app/screens/status_screen.dart';
import 'package:lifecycle_app/services/controller_client.dart';

class FakeControllerClient implements ControllerClient {
  FakeControllerClient(
    this._onFetch, {
    this.onWake,
    this.onStop,
    this.onListSnapshots,
    this.onCreateSnapshot,
    this.onReplaceHost,
    this.onConfirmDeleteReplaced,
  });

  final Future<HostStatus> Function() _onFetch;
  final Future<HostStatus> Function()? onWake;
  final Future<HostStatus> Function()? onStop;
  final Future<List<VolumeSnapshot>> Function()? onListSnapshots;
  final Future<VolumeSnapshot> Function()? onCreateSnapshot;
  final Future<HostReplacementResult> Function(String snapshotId)? onReplaceHost;
  final Future<void> Function()? onConfirmDeleteReplaced;
  int fetchCount = 0;
  int wakeCount = 0;
  int stopCount = 0;
  int listSnapshotsCount = 0;
  int createSnapshotCount = 0;
  int replaceHostCount = 0;
  String? lastReplacedSnapshotId;
  int confirmDeleteCount = 0;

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

  @override
  Future<List<VolumeSnapshot>> listSnapshots() async {
    listSnapshotsCount++;
    if (onListSnapshots != null) {
      return onListSnapshots!();
    }
    return const <VolumeSnapshot>[];
  }

  @override
  Future<VolumeSnapshot> createSnapshot() async {
    createSnapshotCount++;
    if (onCreateSnapshot != null) {
      return onCreateSnapshot!();
    }
    return const VolumeSnapshot(id: 'vs_created', status: 'waiting');
  }

  @override
  Future<RelayStatus> fetchRelayStatus() async =>
      const RelayStatus(signedIn: true);

  @override
  Future<MobilePairingOffer> createMobilePairing() async =>
      const MobilePairingOffer(pairingUrl: 'orca://pair?code=mobile-test');

  @override
  Future<HostReplacementResult> replaceHost(String snapshotId) async {
    replaceHostCount++;
    lastReplacedSnapshotId = snapshotId;
    if (onReplaceHost != null) {
      return onReplaceHost!(snapshotId);
    }
    return const HostReplacementResult(
      hostId: 'mach-new',
      volumeId: 'vol-new',
      pendingReplacement: PendingReplacement(
        hostId: 'mach-old',
        volumeId: 'vol-old',
      ),
    );
  }

  @override
  Future<void> confirmDeleteReplaced() async {
    confirmDeleteCount++;
    if (onConfirmDeleteReplaced != null) {
      await onConfirmDeleteReplaced!();
    }
  }
}

Widget _wrap(ControllerClient client) {
  return MaterialApp(
    home: HostStatusScreen(client: client),
  );
}

Future<void> _tapVisible(WidgetTester tester, Finder finder) async {
  await tester.ensureVisible(finder);
  await tester.pumpAndSettle();
  await tester.tap(finder);
  await tester.pumpAndSettle();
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

  testWidgets('lists snapshots and triggers on-demand snapshot creation',
      (tester) async {
    var snapshots = <VolumeSnapshot>[
      VolumeSnapshot(
        id: 'vs_1',
        status: 'created',
        sizeBytes: 1048576,
        createdAt: DateTime.utc(2026, 12, 2, 10, 0),
      ),
    ];

    final client = FakeControllerClient(
      () async => const HostStatus(
        state: OrcaHostState.stopped,
        hostId: 'mach-1',
        volumeId: 'vol-1',
      ),
      onListSnapshots: () async => snapshots,
      onCreateSnapshot: () async {
        const created = VolumeSnapshot(id: 'vs_new', status: 'waiting');
        snapshots = <VolumeSnapshot>[created, ...snapshots];
        return created;
      },
    );

    await tester.pumpWidget(_wrap(client));
    await tester.pumpAndSettle();

    expect(find.text('Snapshots'), findsOneWidget);
    expect(find.text('vs_1'), findsOneWidget);
    expect(find.textContaining('created'), findsOneWidget);

    await _tapVisible(
      tester,
      find.widgetWithText(OutlinedButton, 'Create Snapshot'),
    );

    expect(client.createSnapshotCount, 1);
    expect(client.listSnapshotsCount, 2);
    expect(find.text('vs_new'), findsOneWidget);
    expect(find.textContaining('waiting'), findsOneWidget);
  });

  testWidgets(
      'Host Replacement requires confirmation, polls status, and keeps old resources until explicit deletion',
      (tester) async {
    var pollNumber = 0;
    var replaced = false;
    var pendingDeleted = false;
    var currentTime = DateTime(2026, 12, 3, 5, 0, 0);

    final client = FakeControllerClient(
      () async {
        if (!replaced) {
          return const HostStatus(
            state: OrcaHostState.missing,
            hostId: 'mach-old',
            volumeId: 'vol-old',
          );
        }
        final pending = pendingDeleted
            ? null
            : const PendingReplacement(
                hostId: 'mach-old',
                volumeId: 'vol-old',
              );
        if (pollNumber < 2) {
          return HostStatus(
            state: OrcaHostState.starting,
            hostId: 'mach-new',
            volumeId: 'vol-new',
            pendingReplacement: pending,
          );
        }
        return HostStatus(
          state: OrcaHostState.started,
          hostId: 'mach-new',
          volumeId: 'vol-new',
          pendingReplacement: pending,
        );
      },
      onListSnapshots: () async => const <VolumeSnapshot>[
        VolumeSnapshot(id: 'vs_ready', status: 'created'),
        VolumeSnapshot(id: 'vs_wait', status: 'waiting'),
      ],
      onReplaceHost: (snapshotId) async {
        replaced = true;
        return const HostReplacementResult(
          hostId: 'mach-new',
          volumeId: 'vol-new',
          pendingReplacement: PendingReplacement(
            hostId: 'mach-old',
            volumeId: 'vol-old',
          ),
        );
      },
      onConfirmDeleteReplaced: () async {
        pendingDeleted = true;
      },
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

    // Select the created snapshot.
    await _tapVisible(tester, find.text('vs_ready'));

    // Tap Replace Orca Host, then cancel.
    await _tapVisible(
      tester,
      find.widgetWithText(FilledButton, 'Replace Orca Host'),
    );
    expect(find.text('Replace Orca Host?'), findsOneWidget);
    expect(
      find.text(
        'Create a new volume and Orca Host from snapshot vs_ready. The old Orca Host and volume stay until you confirm deletion.',
      ),
      findsOneWidget,
    );
    await tester.tap(find.widgetWithText(TextButton, 'Cancel'));
    await tester.pumpAndSettle();
    expect(client.replaceHostCount, 0);

    // Confirm replacement.
    await _tapVisible(
      tester,
      find.widgetWithText(FilledButton, 'Replace Orca Host'),
    );
    await tester.tap(find.widgetWithText(FilledButton, 'Confirm Replace'));
    await tester.pumpAndSettle();

    expect(client.replaceHostCount, 1);
    expect(client.lastReplacedSnapshotId, 'vs_ready');
    expect(client.confirmDeleteCount, 0);
    expect(find.text('Started'), findsOneWidget);
    expect(find.text('Host ID: mach-new'), findsOneWidget);

    // Pending old resources card is displayed until user confirms deletion.
    expect(find.text('Pending Old Host Deletion'), findsOneWidget);
    expect(find.textContaining('mach-old'), findsOneWidget);
    expect(find.textContaining('vol-old'), findsOneWidget);

    // Tap Delete Old Host, then cancel.
    await _tapVisible(
      tester,
      find.widgetWithText(FilledButton, 'Delete Old Host'),
    );
    expect(find.text('Delete Old Orca Host?'), findsOneWidget);
    await tester.tap(find.widgetWithText(TextButton, 'Cancel'));
    await tester.pumpAndSettle();
    expect(client.confirmDeleteCount, 0);
    expect(find.text('Pending Old Host Deletion'), findsOneWidget);

    // Confirm deletion of old resources.
    await _tapVisible(
      tester,
      find.widgetWithText(FilledButton, 'Delete Old Host'),
    );
    await tester.tap(find.widgetWithText(FilledButton, 'Confirm Delete'));
    await tester.pumpAndSettle();

    expect(client.confirmDeleteCount, 1);
    expect(find.text('Pending Old Host Deletion'), findsNothing);
    expect(find.text('Old Orca Host resources deleted.'), findsOneWidget);
  });

  testWidgets('401 on replacement or delete old host triggers onUnauthorized',
      (tester) async {
    var unauthorizedCalls = 0;

    final client = FakeControllerClient(
      () async => const HostStatus(
        state: OrcaHostState.started,
        hostId: 'mach-new',
        volumeId: 'vol-new',
        pendingReplacement: PendingReplacement(
          hostId: 'mach-old',
          volumeId: 'vol-old',
        ),
      ),
      onConfirmDeleteReplaced: () async {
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

    await _tapVisible(
      tester,
      find.widgetWithText(FilledButton, 'Delete Old Host'),
    );
    await tester.tap(find.widgetWithText(FilledButton, 'Confirm Delete'));
    await tester.pumpAndSettle();

    expect(unauthorizedCalls, 1);
  });

  testWidgets('401 on listing snapshots triggers onUnauthorized',
      (tester) async {
    var unauthorizedCalls = 0;

    final client = FakeControllerClient(
      () async => const HostStatus(
        state: OrcaHostState.started,
        hostId: 'mach-1',
        volumeId: 'vol-1',
      ),
      onListSnapshots: () async {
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

    expect(unauthorizedCalls, 1);
  });

  testWidgets('displays Connection Chain card with controller and host details',
      (tester) async {
    final client = FakeControllerClient(
      () async => const HostStatus(
        state: OrcaHostState.stopped,
        hostId: 'mach-99',
        volumeId: 'vol-99',
        hostApp: 'mydev-host',
        region: 'sin',
      ),
    );

    await tester.pumpWidget(
      MaterialApp(
        home: HostStatusScreen(
          client: client,
          controllerUrl: Uri.parse('https://mydev-controller.fly.dev'),
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text('Connection Chain'), findsOneWidget);
    expect(
      find.text(
        'Lifecycle App -> Lifecycle Controller: https://mydev-controller.fly.dev',
      ),
      findsOneWidget,
    );
    expect(
      find.text('Lifecycle Controller -> Orca Host: mydev-host (mach-99, sin)'),
      findsOneWidget,
    );
  });
}
