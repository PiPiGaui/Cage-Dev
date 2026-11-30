package io.github.leexeo.cage.mobile;

import android.content.Context;
import android.net.ConnectivityManager;
import android.net.LinkProperties;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.os.Handler;
import java.util.HashSet;
import java.util.Objects;

// Observe the path Android selects for this app. Do not bind sockets to a
// physical interface: the user's VPN must continue to choose the route.
final class RelayNetworkObserver extends ConnectivityManager.NetworkCallback {
    private final ConnectivityManager manager;
    private final Handler main;
    private final Runnable changed;
    private Network network;
    private LinkProperties properties;
    private int transports = -1;
    private boolean registered;

    RelayNetworkObserver(Context context, Handler main, Runnable changed) {
        manager = context.getSystemService(ConnectivityManager.class);
        this.main = main;
        this.changed = changed;
        if (manager == null) return;
        try {
            network = manager.getActiveNetwork();
            manager.registerDefaultNetworkCallback(this, main);
            registered = true;
        } catch (SecurityException | IllegalStateException ignored) {
            // Without monitoring, ordinary authenticated reads still recover.
        }
    }

    boolean online() { return !registered || network != null; }

    private void notifyChange() {
        main.removeCallbacks(changed);
        main.postDelayed(changed, 300);
    }

    @Override public void onAvailable(Network next) {
        if (!registered || next.equals(network)) return;
        network = next; transports = -1; properties = null;
        notifyChange();
    }
    @Override public void onLost(Network old) {
        if (!registered || !old.equals(network)) return;
        network = null; transports = -1; properties = null;
        notifyChange();
    }
    @Override public void onCapabilitiesChanged(Network current, NetworkCapabilities caps) {
        if (!registered || !current.equals(network)) return;
        // A VPN may keep its own Network handle across Wi-Fi/cellular handoff.
        int active = 0;
        for (int t : new int[]{NetworkCapabilities.TRANSPORT_WIFI, NetworkCapabilities.TRANSPORT_CELLULAR,
                NetworkCapabilities.TRANSPORT_ETHERNET, NetworkCapabilities.TRANSPORT_VPN}) {
            if (caps.hasTransport(t)) active |= 1 << t;
        }
        if (transports != -1 && transports != active) notifyChange();
        transports = active;
    }
    @Override public void onLinkPropertiesChanged(Network current, LinkProperties next) {
        if (!registered || !current.equals(network)) return;
        if (properties != null && (!Objects.equals(properties.getInterfaceName(), next.getInterfaceName())
                || !new HashSet<>(properties.getLinkAddresses()).equals(new HashSet<>(next.getLinkAddresses()))
                || !new HashSet<>(properties.getRoutes()).equals(new HashSet<>(next.getRoutes()))
                || !properties.getDnsServers().equals(next.getDnsServers()))) notifyChange();
        properties = next;
    }
    void close() {
        main.removeCallbacks(changed);
        if (registered) {
            registered = false;
            manager.unregisterNetworkCallback(this);
        }
    }
}
