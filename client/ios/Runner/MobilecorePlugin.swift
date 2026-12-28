import Flutter
import Foundation
import UIKit
import UserNotifications

#if canImport(Mobilecore)
import Mobilecore
#endif

/// Flutter platform-channel bridge for the embedded Go/SQLite `Mobilecore.xcframework`
/// and local notifications on iOS.
///
/// When `Mobilecore.xcframework` is not yet built/linked (run
/// `client/scripts/build-mobilecore-xcframework.sh` on macOS), engine lifecycle calls
/// return a structured `UNAVAILABLE` `FlutterError` instead of crashing.
final class MobilecorePlugin: NSObject, FlutterPlugin, FlutterStreamHandler {

  static let localEngineChannel = "dev.bryfo.mobile/local_engine"
  static let engineEventsChannel = "dev.bryfo.mobile/engine_events"
  static let backgroundChannel = "dev.bryfo.mobile/background"

  private var eventSink: FlutterEventSink?
  private var pendingTargetUrl: String?
  private let ioQueue = DispatchQueue(label: "dev.bryfo.mobile.engine", qos: .userInitiated)

  #if canImport(Mobilecore)
  private var engine: MobilecoreEngine?
  private var recentLogs: [String] = []
  private let logLock = NSLock()
  #endif

  static func register(with registrar: FlutterPluginRegistrar) {
    let instance = MobilecorePlugin()
    let messenger = registrar.messenger()

    let engineMethodChannel = FlutterMethodChannel(
      name: localEngineChannel,
      binaryMessenger: messenger
    )
    registrar.addMethodCallDelegate(instance, channel: engineMethodChannel)

    let backgroundMethodChannel = FlutterMethodChannel(
      name: backgroundChannel,
      binaryMessenger: messenger
    )
    backgroundMethodChannel.setMethodCallHandler(instance.handleBackgroundCall)

    let eventsChannel = FlutterEventChannel(
      name: engineEventsChannel,
      binaryMessenger: messenger
    )
    eventsChannel.setStreamHandler(instance)

    registrar.addApplicationDelegate(instance)
  }

  func handle(_ call: FlutterMethodCall, result: @escaping FlutterResult) {
    let args = call.arguments as? [String: Any]

    #if canImport(Mobilecore)
    ioQueue.async { [weak self] in
      guard let self = self else { return }
      self.handleMobilecoreCall(call.method, args: args, result: result)
    }
    #else
    switch call.method {
    case "getStatus":
      result([
        "state": "unavailable",
        "port": 0,
        "url": NSNull(),
        "error": "Mobilecore.xcframework is not linked in this build",
        "paused": false,
        "running": false,
      ])
    case "getRecentLogs":
      result([String]())
    default:
      result(
        FlutterError(
          code: "UNAVAILABLE",
          message: "Mobilecore.xcframework is not linked. Run client/scripts/build-mobilecore-xcframework.sh on macOS.",
          details: nil
        )
      )
    }
    #endif
  }

  private func handleBackgroundCall(_ call: FlutterMethodCall, result: @escaping FlutterResult) {
    let args = call.arguments as? [String: Any]

    switch call.method {
    case "scheduleSync":
      // BGAppRefreshTask scheduling hook: integrate BGTaskScheduler when signing entitlements are configured.
      result(nil)
    case "cancelSync":
      result(nil)
    case "requestNotificationPermission":
      UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound, .badge]) { granted, error in
        DispatchQueue.main.async {
          if let error = error {
            result(FlutterError(code: "NOTIFICATION_PERMISSION_FAILED", message: error.localizedDescription, details: nil))
          } else {
            result(granted)
          }
        }
      }
    case "showNotification":
      let title = (args?["title"] as? String) ?? "Bryfo"
      let body = (args?["body"] as? String) ?? ""
      let url = args?["url"] as? String
      let otpCode = (args?["otpCode"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines)

      let content = UNMutableNotificationContent()
      if let otp = otpCode, !otp.isEmpty {
        content.title = "Verification code: \(otp)"
        content.body = body.isEmpty ? title : "\(title) — \(body)"
      } else {
        content.title = title
        content.body = body
      }
      content.sound = .default
      if let url = url, !url.isEmpty {
        content.userInfo = ["target_url": url]
      }

      let request = UNNotificationRequest(
        identifier: UUID().uuidString,
        content: content,
        trigger: nil
      )
      UNUserNotificationCenter.current().add(request) { error in
        DispatchQueue.main.async {
          if let error = error {
            result(FlutterError(code: "NOTIFICATION_FAILED", message: error.localizedDescription, details: nil))
          } else {
            result(nil)
          }
        }
      }
    case "getInitialTargetUrl":
      let url = pendingTargetUrl
      pendingTargetUrl = nil
      result(url)
    default:
      result(FlutterMethodNotImplemented)
    }
  }

  func onListen(withArguments arguments: Any?, eventSink events: @escaping FlutterEventSink) -> FlutterError? {
    self.eventSink = events
    return nil
  }

  func onCancel(withArguments arguments: Any?) -> FlutterError? {
    self.eventSink = nil
    return nil
  }

  func application(
    _ app: UIApplication,
    open url: URL,
    options: [UIApplication.OpenURLOptionsKey: Any] = [:]
  ) -> Bool {
    guard url.scheme == "bryfo" else { return false }
    let resolved = url.absoluteString
    pendingTargetUrl = resolved
    emitEvent(kind: "app.target_url", payloadJson: "{\"url\":\"\(resolved)\"}")
    return true
  }

  private func emitEvent(kind: String, payloadJson: String) {
    DispatchQueue.main.async { [weak self] in
      self?.eventSink?([
        "kind": kind,
        "payload": payloadJson,
      ])
    }
  }

  #if canImport(Mobilecore)
  private func handleMobilecoreCall(
    _ method: String,
    args: [String: Any]?,
    result: @escaping FlutterResult
  ) {
    let finish: (Any?) -> Void = { value in
      DispatchQueue.main.async { result(value) }
    }

    switch method {
    case "start":
      let preferredPort = (args?["preferredPort"] as? Int) ?? 18470
      do {
        if let existing = engine, existing.isRunning() {
          finish(statusMap(for: existing, state: "running"))
          return
        }
        let cfg = MobilecoreConfig()
        let appSupport = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first!
        let dataDir = appSupport.appendingPathComponent("bryfo-local", isDirectory: true)
        try FileManager.default.createDirectory(at: dataDir, withIntermediateDirectories: true)
        cfg.dataDir = dataDir.path
        cfg.webDistDir = ""
        // Replace with Keychain-backed master key helper before shipping iOS Local Mode.
        cfg.preferredPort = preferredPort
        cfg.workerConcurrency = 2
        cfg.enableIDLE = true
        cfg.logLevel = "info"

        var startError: NSError?
        guard let started = MobilecoreStartWithConfig(cfg, &startError) else {
          finish(FlutterError(code: "ENGINE_START_FAILED", message: startError?.localizedDescription ?? "Unknown error", details: nil))
          return
        }
        started.setEventListener(self)
        self.engine = started
        finish(statusMap(for: started, state: "running"))
      } catch {
        finish(FlutterError(code: "ENGINE_START_FAILED", message: error.localizedDescription, details: nil))
      }
    case "restart":
      try? engine?.stop()
      engine = nil
      handleMobilecoreCall("start", args: args, result: result)
    case "stop":
      try? engine?.stop()
      engine = nil
      finish(["state": "stopped", "port": 0, "url": NSNull(), "error": NSNull(), "paused": false, "running": false])
    case "pause":
      guard let engine = engine else {
        finish(["state": "stopped", "port": 0, "url": NSNull(), "error": NSNull(), "paused": false, "running": false])
        return
      }
      do {
        try engine.pause()
        finish(statusMap(for: engine, state: "paused"))
      } catch {
        finish(FlutterError(code: "ENGINE_PAUSE_FAILED", message: error.localizedDescription, details: nil))
      }
    case "resume":
      guard let engine = engine else {
        handleMobilecoreCall("start", args: args, result: result)
        return
      }
      do {
        try engine.resume()
        finish(statusMap(for: engine, state: "running"))
      } catch {
        finish(FlutterError(code: "ENGINE_RESUME_FAILED", message: error.localizedDescription, details: nil))
      }
    case "trimMemory":
      engine?.trimMemory()
      finish(nil)
    case "syncNow":
      guard let engine = engine else {
        finish(FlutterError(code: "ENGINE_SYNC_FAILED", message: "Local engine is not initialized", details: nil))
        return
      }
      var synced: Int = 0
      do {
        try engine.syncNow(&synced)
        finish(synced)
      } catch {
        finish(FlutterError(code: "ENGINE_SYNC_FAILED", message: error.localizedDescription, details: nil))
      }
    case "getStatus":
      if let engine = engine {
        let state = engine.isPaused() ? "paused" : (engine.isRunning() ? "running" : "stopped")
        finish(statusMap(for: engine, state: state))
      } else {
        finish(["state": "stopped", "port": 0, "url": NSNull(), "error": NSNull(), "paused": false, "running": false])
      }
    case "bootstrapSessionCookie":
      finish(FlutterError(code: "UNIMPLEMENTED", message: "iOS Keychain bootstrap pending Mobilecore.xcframework integration", details: nil))
    case "getRecentLogs":
      logLock.lock()
      let snapshot = recentLogs
      logLock.unlock()
      finish(snapshot)
    default:
      finish(FlutterMethodNotImplemented)
    }
  }

  private func statusMap(for engine: MobilecoreEngine, state: String) -> [String: Any] {
    let url = engine.baseURL()
    return [
      "state": state,
      "port": engine.port(),
      "url": url.isEmpty ? NSNull() : url,
      "error": NSNull(),
      "paused": engine.isPaused(),
      "running": state == "running" && !engine.isPaused(),
    ]
  }
  #endif
}

#if canImport(Mobilecore)
extension MobilecorePlugin: MobilecoreEventListenerProtocol {
  func onEvent(_ kind: String?, payloadJSON: String?) {
    guard let safeKind = kind, !safeKind.isEmpty else { return }
    emitEvent(kind: safeKind, payloadJson: payloadJSON ?? "{}")
  }

  func onLog(_ level: String?, message: String?) {
    let line = "[\((level ?? "").uppercased())] \(message ?? "")"
    logLock.lock()
    if recentLogs.count >= 200 {
      recentLogs.removeFirst()
    }
    recentLogs.append(line)
    logLock.unlock()
  }
}
#endif
