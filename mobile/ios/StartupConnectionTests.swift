// swiftc mobile/ios/CageMobile/ConnectionFile.swift mobile/ios/StartupConnectionTests.swift -o /tmp/cage-startup-tests
import Foundation

@main
struct StartupConnectionTests {
    static func main() throws {
        let suite = "CageStartupTests-" + UUID().uuidString
        let defaults = UserDefaults(suiteName: suite)!
        defer { defaults.removePersistentDomain(forName: suite) }
        let pin = "sha256:" + Data(repeating: 0, count: 32).base64EncodedString()
        let otherPin = "sha256:" + Data(repeating: 1, count: 32).base64EncodedString()
        let first = try Host(relay: "https://relay.example", pin: pin)
        let second = try Host(relay: "https://relay.example", pin: otherPin)
        let differentRelay = try Host(relay: "https://other.example", pin: pin)

        var state = StartupConnection.read(from: defaults)
        precondition(state.destination(in: []) == nil)
        precondition(state.destination(in: [first]) == first)
        precondition(state.destination(in: [first, second]) == nil)

        state.lastHost = second
        state.persist(to: defaults)
        state = StartupConnection.read(from: defaults)
        precondition(state.destination(in: [first, second]) == second)
        precondition(state.destination(in: [first]) == nil)
        precondition(state.destination(in: [differentRelay]) == nil)

        state.paused = true
        state.persist(to: defaults)
        precondition(StartupConnection.read(from: defaults).destination(in: [second]) == nil)
        state.lastHost = first; state.paused = false; state.persist(to: defaults)
        precondition(StartupConnection.read(from: defaults).destination(in: [first, second]) == first)
        precondition(StartupConnection.read(from: defaults).destination(in: [differentRelay]) == nil)

        defaults.set(Data([0xff]), forKey: StartupConnection.preference)
        precondition(StartupConnection.read(from: defaults).destination(in: [first]) == nil)
        print("Saved host selection, migration, explicit disconnect and trust identity passed")
    }
}
