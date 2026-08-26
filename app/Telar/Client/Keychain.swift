import Foundation
import Security

/// A provider's API key, in the macOS keychain.
///
/// The keychain and not a file, because this is the one secret the app holds: it is encrypted at
/// rest by the system, it is one copy for the whole machine rather than one per repository, and it
/// never lands in `~/.telar/config.json` or in a `.env` somebody commits.
///
/// The service and the account are what the engine looks under — `security find-generic-password
/// -s dev.telar.provider -a DEEPSEEK_API_KEY` is the same item this writes — so the account IS the
/// environment variable's name. That keeps one vocabulary across the config, the shell and here: a
/// provider names `key_env`, and everything else stores and reads the key under that name.
enum Keychain {
    static let service = "dev.telar.provider"

    /// Saved with `afterFirstUnlock` so a daemon that starts at login can read it without somebody
    /// being at the keyboard. Not `whenUnlocked`, which would leave the loop unable to launch a
    /// routed turn while the screen is locked — which is exactly when it is meant to be working.
    static func save(_ key: String, account: String) throws {
        let trimmed = key.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return try delete(account: account) }
        guard let data = trimmed.data(using: .utf8) else { return }

        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
        ]
        let attributes: [String: Any] = [
            kSecValueData as String: data,
            kSecAttrAccessible as String: kSecAttrAccessibleAfterFirstUnlock,
        ]

        // Update first: adding over an existing item is a duplicate error, and deleting to re-add
        // would drop the access list the user has already answered a dialog about.
        let updated = SecItemUpdate(query as CFDictionary, attributes as CFDictionary)
        if updated == errSecItemNotFound {
            var insert = query
            insert.merge(attributes) { current, _ in current }
            let added = SecItemAdd(insert as CFDictionary, nil)
            guard added == errSecSuccess else { throw KeychainError(status: added) }
            return
        }
        guard updated == errSecSuccess else { throw KeychainError(status: updated) }
    }

    static func read(account: String) -> String? {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
            kSecReturnData as String: true,
            kSecMatchLimit as String: kSecMatchLimitOne,
        ]
        var item: CFTypeRef?
        guard SecItemCopyMatching(query as CFDictionary, &item) == errSecSuccess,
              let data = item as? Data,
              let value = String(data: data, encoding: .utf8)
        else { return nil }
        return value
    }

    static func delete(account: String) throws {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
        ]
        let status = SecItemDelete(query as CFDictionary)
        guard status == errSecSuccess || status == errSecItemNotFound else {
            throw KeychainError(status: status)
        }
    }
}

struct KeychainError: LocalizedError {
    let status: OSStatus

    var errorDescription: String? {
        let detail = SecCopyErrorMessageString(status, nil) as String? ?? "OSStatus \(status)"
        return "The keychain refused it: \(detail)"
    }
}
