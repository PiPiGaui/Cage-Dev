package io.github.leexeo.cage.mobile;

import android.content.SharedPreferences;
import java.lang.reflect.Proxy;
import java.util.HashMap;
import java.util.HashSet;
import java.util.Map;
import java.util.Set;

// JVM regression test. Add Android's SDK android.jar to the compile and run classpaths.
// The real application's Keystore is deliberately not needed for public host selection.
public final class HostSelectionTest {
    private static SharedPreferences preferences(Map<String, Object> values) {
        return (SharedPreferences) Proxy.newProxyInstance(HostSelectionTest.class.getClassLoader(),
                new Class<?>[] {SharedPreferences.class}, (object, method, args) -> {
            switch (method.getName()) {
                case "contains": return values.containsKey(args[0]);
                case "getString": case "getStringSet": return values.getOrDefault(args[0], args[1]);
                case "edit":
                    Map<String, Object> changed = new HashMap<>();
                    Set<String> removed = new HashSet<>();
                    return Proxy.newProxyInstance(HostSelectionTest.class.getClassLoader(),
                            new Class<?>[] {SharedPreferences.Editor.class}, (editor, action, params) -> {
                        switch (action.getName()) {
                            case "putString": case "putStringSet": changed.put((String) params[0], params[1]); return editor;
                            case "remove": removed.add((String) params[0]); return editor;
                            case "apply": case "commit":
                                for (String key : removed) values.remove(key);
                                values.putAll(changed);
                                return action.getName().equals("commit") ? Boolean.TRUE : null;
                            default: throw new UnsupportedOperationException(action.getName());
                        }
                    });
                default: throw new UnsupportedOperationException(method.getName());
            }
        });
    }
    private static void check(boolean value, String message) {
        if (!value) throw new AssertionError(message);
    }
    public static void main(String[] args) throws Exception {
        String relay = "https://relay.example";
        String first = HostCredentials.address(relay, "first-pin");
        String second = HostCredentials.address(relay, "second-pin");
        Map<String, Object> values = new HashMap<>();
        SharedPreferences preferences = preferences(values);
        HostCredentials hosts = new HostCredentials(preferences);
        check(hosts.defaultHost().isEmpty(), "first launch");
        values.put("relay", relay); values.put("pin", "first-pin");
        check(hosts.defaultHost().isEmpty(), "verified address alone is not a saved pairing");
        values.put("sealed-lookup-v1", "existing-sealed-value");
        check(hosts.defaultHost().equals(first), "reuse the previous single pairing");
        hosts.rememberSelection(first);
        values.put("saved-host-addresses", new HashSet<>(java.util.Arrays.asList(first, second)));
        byte[] key = java.security.MessageDigest.getInstance("SHA-256").digest(
                ("Cage saved host v1\n" + second).getBytes(java.nio.charset.StandardCharsets.UTF_8));
        values.put("host-lookup-v2-" + java.util.Base64.getUrlEncoder().encodeToString(key), "second-sealed-value");
        hosts.rememberSelection(second);
        check(second.equals(hosts.currentAddress()) && "second-sealed-value".equals(values.get("sealed-lookup-v1")),
                "fingerprint settings and encrypted lookup follow the selected host");

        hosts.rememberName(second, "Second Mac");
        HostCredentials restarted = new HostCredentials(preferences);
        check(restarted.defaultHost().equals(second) && restarted.name(second).equals("Second Mac"), "select and reopen");
        restarted.disconnected(first);
        check(restarted.defaultHost().equals(second), "disconnecting another computer must not change the default");
        restarted.disconnected(second);
        check(new HostCredentials(preferences).defaultHost().isEmpty(), "manual disconnect survives restart");
        check(restarted.savedHosts().size() == 2, "disconnect preserves both pairings");
        restarted.rememberSelection(first);
        check(restarted.defaultHost().equals(first), "manual selection resumes auto connect");
        restarted.rememberSelection(HostCredentials.address(relay, "unpaired-pin"));
        check(restarted.defaultHost().isEmpty(), "a one-use or unpaired address is never auto-connected");
        restarted.rememberSelection(first);
        restarted.forget();
        check(restarted.defaultHost().isEmpty() && !restarted.savedHosts().contains(first) && restarted.savedHosts().contains(second),
                "forget only the selected host, do not auto-connect to a different host");
        System.out.println("Android default host selection passed");
    }
}
