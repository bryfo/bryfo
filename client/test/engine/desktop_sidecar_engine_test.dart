import 'dart:convert';
import 'dart:io';

import 'package:bryfo_client/core/engine/desktop_sidecar_engine.dart';
import 'package:bryfo_client/core/engine/local_engine_interface.dart';
import 'package:bryfo_client/core/platform/deep_link_handler.dart';
import 'package:bryfo_client/core/platform/update_checker.dart';
import 'package:crypto/crypto.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:path/path.dart' as p;

class _FakeSecretStorage implements SecretStorageAdapter {
  _FakeSecretStorage({this.value, this.throwOnRead = false});

  String? value;
  bool throwOnRead;
  int writeCalls = 0;

  factory _FakeSecretStorage.withValue(String v) =>
      _FakeSecretStorage(value: v);

  @override
  Future<String?> read(String key) async {
    if (throwOnRead) {
      throw const HttpException('keyring locked');
    }
    return value;
  }

  @override
  Future<void> write(String key, String value) async {
    writeCalls += 1;
    this.value = value;
  }

  @override
  Future<void> delete(String key) async {
    value = null;
  }
}

void main() {
  late Directory tempDir;

  setUp(() async {
    tempDir = await Directory.systemTemp.createTemp('bryfo_engine_test_');
  });

  tearDown(() async {
    if (await tempDir.exists()) {
      await tempDir.delete(recursive: true);
    }
  });

  group('Lockfile management', () {
    test('rejects when a live PID holds bryfo.lock', () async {
      final lockPath = p.join(tempDir.path, 'bryfo.lock');
      await File(lockPath).writeAsString(jsonEncode({'pid': 424242}));

      final engine = DesktopSidecarEngine(
        dataDir: tempDir.path,
        secretStorage: _FakeSecretStorage(),
        pidLivenessChecker: (pid) async => pid == 424242,
      );

      await expectLater(
        () => engine.acquireLock(tempDir.path, port: 18470),
        throwsA(isA<LocalEngineLockException>()),
      );

      await engine.dispose();
    });

    test('reclaims stale lockfile when PID is dead and releases on stop',
        () async {
      final lockPath = p.join(tempDir.path, 'bryfo.lock');
      await File(lockPath).writeAsString(jsonEncode({'pid': 999991}));

      final engine = DesktopSidecarEngine(
        dataDir: tempDir.path,
        secretStorage: _FakeSecretStorage(),
        pidLivenessChecker: (_) async => false,
      );

      final lock = await engine.acquireLock(tempDir.path, port: 18471);
      expect(await lock.exists(), isTrue);
      final parsed = jsonDecode(await lock.readAsString()) as Map<String, dynamic>;
      expect(parsed['pid'], pid);
      expect(parsed['port'], 18471);

      await engine.dispose();
    });

    test('reclaims corrupt lockfile content', () async {
      final lockPath = p.join(tempDir.path, 'bryfo.lock');
      await File(lockPath).writeAsString('not-valid-json{{{');

      final engine = DesktopSidecarEngine(
        dataDir: tempDir.path,
        secretStorage: _FakeSecretStorage(),
      );

      final lock = await engine.acquireLock(tempDir.path);
      final parsed = jsonDecode(await lock.readAsString()) as Map<String, dynamic>;
      expect(parsed['pid'], pid);

      await engine.dispose();
    });
  });

  group('Port probing', () {
    test('skips occupied loopback port and returns next free port', () async {
      final busy = await ServerSocket.bind(InternetAddress.loopbackIPv4, 0);
      addTearDown(() => busy.close());

      final engine = DesktopSidecarEngine(
        dataDir: tempDir.path,
        secretStorage: _FakeSecretStorage(),
        portProbeSpan: 10,
      );
      addTearDown(() => engine.dispose());

      final chosen = await engine.findAvailablePort(preferredPort: busy.port);
      expect(chosen, greaterThan(busy.port));
      expect(chosen, lessThanOrEqualTo(busy.port + 10));
    });
  });

  group('Master key fail-closed guarantees', () {
    test('generates valid v1:<base64> 256-bit key and marker on clean install',
        () async {
      final store = _FakeSecretStorage();
      final engine = DesktopSidecarEngine(
        dataDir: tempDir.path,
        secretStorage: store,
      );
      addTearDown(() => engine.dispose());

      final key = await engine.loadOrCreateMasterKey(tempDir.path);
      expect(key, startsWith('v1:'));
      final raw = base64Decode(key.substring(3));
      expect(raw.length, 32);
      expect(store.writeCalls, 1);
      expect(
        await File(p.join(tempDir.path, 'master.key.enc')).exists(),
        isTrue,
      );

      // Second load returns the exact same key without overwriting.
      final key2 = await engine.loadOrCreateMasterKey(tempDir.path);
      expect(key2, key);
      expect(store.writeCalls, 1);
    });

    test('fails closed and never overwrites when keyring read throws',
        () async {
      final store = _FakeSecretStorage(throwOnRead: true);
      final engine = DesktopSidecarEngine(
        dataDir: tempDir.path,
        secretStorage: store,
      );
      addTearDown(() => engine.dispose());

      await expectLater(
        () => engine.loadOrCreateMasterKey(tempDir.path),
        throwsA(isA<LocalEngineKeyError>()),
      );
      expect(store.writeCalls, 0);
    });

    test('fails closed when stored key is malformed', () async {
      final store = _FakeSecretStorage.withValue('corrupted-not-v1');
      final engine = DesktopSidecarEngine(
        dataDir: tempDir.path,
        secretStorage: store,
      );
      addTearDown(() => engine.dispose());

      await expectLater(
        () => engine.loadOrCreateMasterKey(tempDir.path),
        throwsA(isA<LocalEngineKeyError>()),
      );
      expect(store.writeCalls, 0);
      expect(store.value, 'corrupted-not-v1');
    });

    test('fails closed when marker exists but keyring entry is missing',
        () async {
      await File(p.join(tempDir.path, 'master.key.enc'))
          .writeAsString('{"storageKey":"bryfo_local_master_key_v1"}');
      final store = _FakeSecretStorage();
      final engine = DesktopSidecarEngine(
        dataDir: tempDir.path,
        secretStorage: store,
      );
      addTearDown(() => engine.dispose());

      await expectLater(
        () => engine.loadOrCreateMasterKey(tempDir.path),
        throwsA(isA<LocalEngineKeyError>()),
      );
      expect(store.writeCalls, 0);
    });

    test('fails closed when bryfo.db exists but keyring entry is missing',
        () async {
      await File(p.join(tempDir.path, 'bryfo.db')).writeAsString('sqlite');
      final store = _FakeSecretStorage();
      final engine = DesktopSidecarEngine(
        dataDir: tempDir.path,
        secretStorage: store,
      );
      addTearDown(() => engine.dispose());

      await expectLater(
        () => engine.loadOrCreateMasterKey(tempDir.path),
        throwsA(isA<LocalEngineKeyError>()),
      );
      expect(store.writeCalls, 0);
    });
  });

  group('Sanitized environment', () {
    test('strips unrelated secrets and sets required local mode variables', () {
      final engine = DesktopSidecarEngine(
        dataDir: tempDir.path,
        secretStorage: _FakeSecretStorage(),
        environmentProvider: const {
          'PATH': '/usr/bin',
          'HOME': '/home/example',
          'AWS_SECRET_ACCESS_KEY': 'should-not-leak',
          'GITHUB_TOKEN': 'should-not-leak',
        },
      );
      addTearDown(() => engine.dispose());

      final env = engine.buildSanitizedEnvironment(
        port: 18470,
        dataDir: tempDir.path,
        masterKey: 'v1:test',
        bootToken: 'tok123',
      );

      expect(env['PATH'], '/usr/bin');
      expect(env['AWS_SECRET_ACCESS_KEY'], isNull);
      expect(env['GITHUB_TOKEN'], isNull);
      expect(env['DEPLOYMENT_MODE'], 'local');
      expect(env['APP_MODE'], 'all');
      expect(env['LISTEN_ADDR'], '127.0.0.1:18470');
      expect(env['APP_PUBLIC_URL'], 'http://127.0.0.1:18470');
      expect(env['DATABASE_URL'], startsWith('sqlite://'));
      expect(env['DATABASE_URL'], endsWith('/bryfo.db'));
      expect(env['WEB_DIST_DIR'], '');
      expect(env['AUTO_MIGRATE'], 'true');
      expect(env['STORAGE_BACKEND'], 'local');
      expect(env['CREDENTIALS_ENCRYPTION_KEYS'], 'v1:test');
      expect(env['BRYFO_LOCAL_BOOT_TOKEN'], 'tok123');
      expect(env['BRYFO_WATCH_STDIN_EOF'], '1');
    });
  });

  group('End-to-end sidecar lifecycle (fake stub server)', () {
    test('starts, passes /readyz, bootstraps session cookie, logs, and stops cleanly',
        () async {
      final stubPath = p.join(tempDir.path, 'fake_bryfo.sh');
      // Uses python3 stdlib HTTP server to implement /readyz, /api/v1/auth/local/bootstrap,
      // /api/v1/mail/sync, and /api/v1/auth/local/shutdown.
      await File(stubPath).writeAsString(r'''#!/usr/bin/env python3
import http.server, json, os, sys, threading

addr = os.environ["LISTEN_ADDR"]
host, port_str = addr.split(":")
port = int(port_str)
token = os.environ["BRYFO_LOCAL_BOOT_TOKEN"]

class Handler(http.server.BaseHTTPRequestHandler):
    def log_message(self, fmt, *args):
        print(f"req: {fmt % args}", flush=True)
    def do_GET(self):
        if self.path == "/readyz":
            body = b'{"status":"ready"}'
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
        else:
            self.send_response(404)
            self.send_header("Content-Length", "0")
            self.end_headers()
    def do_POST(self):
        cl = int(self.headers.get("Content-Length") or "0")
        if cl > 0:
            self.rfile.read(cl)
        if self.path == "/api/v1/auth/local/bootstrap":
            if self.headers.get("X-Bryfo-Local-Boot") != token:
                self.send_response(401)
                self.send_header("Content-Length", "0")
                self.end_headers()
                return
            body = b'{"ok":true}'
            self.send_response(200)
            self.send_header("Set-Cookie", "bryfo_session=abc123session; HttpOnly; SameSite=Lax; Path=/")
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
        elif self.path == "/api/v1/mail/sync":
            if "bryfo_session=abc123session" not in (self.headers.get("Cookie") or ""):
                self.send_response(401)
                self.send_header("Content-Length", "0")
                self.end_headers()
                return
            body = b'{"synced":4}'
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
        elif self.path == "/api/v1/auth/local/shutdown":
            if self.headers.get("X-Bryfo-Local-Boot") != token:
                self.send_response(401)
                self.send_header("Content-Length", "0")
                self.end_headers()
                return
            self.send_response(202)
            self.send_header("Content-Length", "0")
            self.end_headers()
            threading.Thread(target=self.server.shutdown, daemon=True).start()
        else:
            self.send_response(404)
            self.send_header("Content-Length", "0")
            self.end_headers()

print("stub starting", flush=True)
srv = http.server.ThreadingHTTPServer((host, port), Handler)
srv.serve_forever()
print("stub stopped cleanly", flush=True)
''');
      await Process.run('chmod', ['+x', stubPath]);

      final engine = DesktopSidecarEngine(
        dataDir: tempDir.path,
        binaryPathOverride: stubPath,
        secretStorage: _FakeSecretStorage(),
        readyTimeout: const Duration(seconds: 10),
        autoRestartOnCrash: false,
      );

      final states = <LocalEngineState>[];
      final sub = engine.statusStream.listen((s) => states.add(s.state));
      addTearDown(() => sub.cancel());

      final snap = await engine.start(preferredPort: 18590);
      expect(snap.state, LocalEngineState.running);
      expect(snap.url, startsWith('http://127.0.0.1:'));
      expect(snap.mcpUrl, '${snap.url}/mcp');

      final boot = await engine.bootstrapSessionCookie();
      expect(boot.sessionCookieValue, 'abc123session');
      expect(boot.rawSetCookieHeader, contains('bryfo_session=abc123session'));

      final synced = await engine.syncNow();
      expect(synced, 4);

      await engine.pause();
      expect(engine.currentStatus.paused, isTrue);
      expect(engine.currentStatus.state, LocalEngineState.paused);

      await engine.resume();
      expect(engine.currentStatus.paused, isFalse);
      expect(engine.currentStatus.state, LocalEngineState.running);

      final logs = await engine.getRecentLogs();
      expect(logs.any((l) => l.contains('stub starting')), isTrue);

      final stopped = await engine.stop();
      expect(stopped.state, LocalEngineState.stopped);
      expect(
        await File(p.join(tempDir.path, 'bryfo.lock')).exists(),
        isFalse,
      );
      expect(states, containsAll([
        LocalEngineState.starting,
        LocalEngineState.running,
        LocalEngineState.paused,
        LocalEngineState.stopped,
      ]));

      await engine.dispose();
    }, skip: Platform.isWindows ? 'POSIX stub script' : false);
  });

  group('DesktopOAuthCoordinator PKCE', () {
    test('generates S256 challenge and enforces single-use + TTL', () {
      var now = DateTime.utc(2026, 12, 28, 12, 0, 0);
      final coordinator = DesktopOAuthCoordinator(
        ttl: const Duration(minutes: 10),
        clock: () => now,
      );

      final session = coordinator.startSession();
      final expectedChallenge = base64UrlEncode(
        sha256.convert(ascii.encode(session.codeVerifier)).bytes,
      ).replaceAll('=', '');
      expect(session.codeChallenge, expectedChallenge);
      expect(session.codeChallengeMethod, 'S256');
      expect(coordinator.pendingCount, 1);

      // Wrong scheme ignored.
      expect(
        coordinator.consumeCallback(
          Uri.parse('https://evil.example/?state=${session.state}&code=x'),
        ),
        isNull,
      );

      // Valid callback succeeds once.
      final cb = coordinator.consumeCallback(
        Uri.parse('bryfo://oauth/callback?state=${session.state}&code=auth123'),
      );
      expect(cb, isNotNull);
      expect(cb!.code, 'auth123');
      expect(cb.codeVerifier, session.codeVerifier);

      // Replay rejected.
      expect(
        coordinator.consumeCallback(
          Uri.parse('bryfo://oauth/callback?state=${session.state}&code=auth123'),
        ),
        isNull,
      );

      // Expired session rejected.
      final expiring = coordinator.startSession();
      now = now.add(const Duration(minutes: 11));
      expect(
        coordinator.consumeCallback(
          Uri.parse('bryfo://oauth/callback?state=${expiring.state}&code=late'),
        ),
        isNull,
      );
      expect(coordinator.pendingCount, 0);
    });
  });

  group('UpdateChecker & SemVer', () {
    test('compares semantic versions including prerelease and build metadata', () {
      expect(
        SemVer.tryParse('v0.5.0')!.compareTo(SemVer.tryParse('0.4.9+400')!),
        greaterThan(0),
      );
      expect(
        SemVer.tryParse('1.0.0-alpha.1')!.compareTo(SemVer.tryParse('1.0.0')!),
        lessThan(0),
      );
      expect(
        SemVer.tryParse('1.0.0-beta.2')!
            .compareTo(SemVer.tryParse('1.0.0-beta.10')!),
        lessThan(0),
      );
      expect(
        SemVer.tryParse('0.4.0+1')!.compareTo(SemVer.tryParse('v0.4.0')!),
        0,
      );
    });

    test('parses GitHub Releases payload for available and up-to-date states',
        () async {
      final availableChecker = UpdateChecker(
        fetchJson: (_) async => jsonEncode({
          'tag_name': 'v0.5.0',
          'html_url': 'https://github.com/bryfo/bryfo/releases/tag/v0.5.0',
          'body': 'Release notes here',
          'assets': [
            {
              'name': 'bryfo-linux-x64.tar.gz',
              'browser_download_url':
                  'https://example.com/bryfo-linux-x64.tar.gz',
              'size': 123456,
            }
          ],
        }),
      );

      final avail = await availableChecker.checkForUpdates(currentVersion: '0.4.0');
      expect(avail.status, UpdateCheckStatus.updateAvailable);
      expect(avail.hasUpdate, isTrue);
      expect(avail.latestVersion, '0.5.0');
      expect(avail.notes, 'Release notes here');
      expect(avail.assets, hasLength(1));
      expect(avail.assets.first.name, 'bryfo-linux-x64.tar.gz');

      final same = await availableChecker.checkForUpdates(currentVersion: '0.5.0');
      expect(same.status, UpdateCheckStatus.upToDate);
      expect(same.hasUpdate, isFalse);

      final errorChecker = UpdateChecker(
        fetchJson: (_) async => throw const SocketException('offline'),
      );
      final err = await errorChecker.checkForUpdates(currentVersion: '0.4.0');
      expect(err.status, UpdateCheckStatus.error);
      expect(err.errorMessage, isNotEmpty);
    });
  });
}
