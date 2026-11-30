package io.github.leexeo.cage.mobile;

import android.util.Base64;
import android.webkit.WebView;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.util.UUID;
import org.json.JSONObject;

/** Receives a user-selected WebView Blob in chunks on WorkspaceFiles' serial worker. */
final class LocalPdfPreview {
    private final File cache;
    private WebView owner;
    private String transfer;
    private File partial;
    private long size;

    LocalPdfPreview(File cache) { this.cache = cache; }

    void cleanInterrupted() {
        File[] stale = cache.listFiles((dir, name) -> name.startsWith("cage-local-pdf-") && name.endsWith(".pdf"));
        if (stale == null) return;
        long yesterday = System.currentTimeMillis() - 24L * 60 * 60 * 1000;
        for (File file : stale) {
            if (file.isFile() && file.lastModified() < yesterday) file.delete();
        }
    }

    void clear() {
        if (partial != null) partial.delete();
        partial = null;
        owner = null;
        transfer = null;
    }

    void cancel(WebView view, String id) {
        if (owner == view && id.equals(transfer)) clear();
    }

    File append(WebView view, JSONObject message) throws Exception {
        String id = message.getString("id");
        if (!UUID.fromString(id).toString().equals(id)) throw new IOException("Invalid transfer");
        long start = message.getLong("offset"), total = message.getLong("size");
        String encoded = message.getString("data");
        if (total <= 0 || start < 0 || start >= total || encoded.isEmpty() || encoded.length() > 65536)
            throw new IOException("Invalid PDF chunk");
        byte[] bytes = Base64.decode(encoded, Base64.NO_WRAP);
        if (bytes.length == 0 || bytes.length > total - start) throw new IOException("Invalid PDF chunk");
        if (start == 0) {
            clear();
            if (total > cache.getUsableSpace()) throw new IOException("Device storage full");
            partial = File.createTempFile("cage-local-pdf-", ".pdf", cache);
            owner = view;
            transfer = id;
            size = total;
        }
        if (owner != view || !id.equals(transfer) || partial == null || total != size || start != partial.length())
            throw new IOException("PDF transfer changed");
        try (FileOutputStream out = new FileOutputStream(partial, true)) { out.write(bytes); }
        if (partial.length() < size) return null;
        File finished = partial;
        partial = null;
        clear();
        return finished;
    }
}
