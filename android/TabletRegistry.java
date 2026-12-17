package io.github.yarkivaev.tablet;

import android.content.Context;
import android.content.SharedPreferences;
import org.json.JSONObject;
import org.json.JSONException;
import java.net.HttpURLConnection;
import java.net.URL;
import java.io.*;
import java.util.HashMap;
import java.util.Map;
import java.nio.charset.StandardCharsets;

/** Copy this dependency-free Android adapter into each release. Call sync on a serial worker. */
public final class TabletRegistry {
    private boolean telemetry;
    private int failures;
    private final SharedPreferences store;
    private final String base;
    private final String app;
    private final String version;
    private final int width, height;

    public TabletRegistry(Context context, String base, String app) {
        if (!base.startsWith("https://") && !"http://10.0.2.2:8787".equals(base)) {
            throw new IllegalArgumentException("HTTPS required");
        }
        try {
            version = context.getPackageManager().getPackageInfo(context.getPackageName(), 0).versionName;
        } catch (android.content.pm.PackageManager.NameNotFoundException e) {
            throw new IllegalStateException(e);
        }
        android.util.DisplayMetrics pixels = context.getResources().getDisplayMetrics();
        width = pixels.widthPixels;
        height = pixels.heightPixels;
        this.app = app;
        this.base = base;
        store = context.getSharedPreferences("tablet-core", Context.MODE_PRIVATE);
    }

    // Only a hint for the administrator. Do not collect MAC, serial, SSID or Android ID.
    private static String localAddress() {
        try {
            java.util.Enumeration<java.net.NetworkInterface> networks = java.net.NetworkInterface.getNetworkInterfaces();
            String candidate = "";
            while (networks != null && networks.hasMoreElements()) {
                java.net.NetworkInterface network = networks.nextElement();
                java.util.Enumeration<java.net.InetAddress> addresses = network.getInetAddresses();
                while (addresses.hasMoreElements()) {
                    java.net.InetAddress address = addresses.nextElement();
                    if (address instanceof java.net.Inet4Address && address.isSiteLocalAddress()) {
                        if (network.getName().startsWith("wlan")) return address.getHostAddress();
                        candidate = address.getHostAddress();
                    }
                }
            }
            return candidate;
        } catch (java.net.SocketException | RuntimeException ignored) {
            return "";
        }
    }

    private static String label(String raw) {
        return raw != null && raw.matches("[\\p{L}\\p{N} ._()+/-]{1,80}") ? raw : "";
    }

    public boolean registered() {
        return store.contains("token") || store.contains("blocked");
    }

    private void save(SharedPreferences.Editor editor) throws IOException {
        if (!editor.commit()) throw new IOException("Cannot save registration");
    }

    public Map<String,String> sync(String screen, boolean retry, String applied) throws IOException {
        return sync(screen, retry, applied, null);
    }

    public Map<String,String> sync(String screen, boolean retry, String applied, Map<String,String> report) throws IOException {
        Map<String,String> state = new HashMap<>();
        if (store.getBoolean("blocked", false) && !retry) {
            state.put("blocked", "true");
            return state;
        }
        String token = store.getString("token", "");
        boolean enroll = token.isEmpty();
        boolean pending = store.contains("code");
        String path = enroll ? "enroll" : pending ? "me" : "heartbeat";
        HttpURLConnection c = (HttpURLConnection) new URL(base + "/v1/" + path).openConnection();
        try {
            c.setRequestProperty("X-Tablet-App", app);
            c.setConnectTimeout(5000);
            c.setReadTimeout(5000);
            c.setInstanceFollowRedirects(false);
            if (!enroll) c.setRequestProperty("Authorization", "Bearer " + token);
            if (!pending || enroll) {
                JSONObject body = new JSONObject();
                if (enroll) body.put("brand", label(android.os.Build.MANUFACTURER))
                    .put("model", label(android.os.Build.MODEL)).put("android", android.os.Build.VERSION.RELEASE)
                    .put("apk", version).put("width", width).put("height", height).put("localIp", localAddress());
                if (!enroll) body.put("screen", screen).put("responsive", true).put("applied", applied == null ? 0 : Integer.parseInt(applied));
                if (!enroll && report != null) {
                    if (telemetry) {
                        JSONObject stats = new JSONObject();
                        for (String key : new String[]{"events", "pending", "loadMs", "phase"}) {
                            String value = report.get(key);
                            if (value != null && value.length() <= 768) stats.put(key, value);
                        }
                        stats.put("errors", failures);
                        body.put("telemetry", stats);
                        body.put("responsive", !"false".equals(report.get("responsive")));
                    }
                    body.put("apk", version).put("ready", "true".equals(report.get("ready")));
                    for (String key : new String[]{"command","outcome","build"}) {
                        body.put(key, report.get(key));
                    }
                }
                c.setRequestMethod("POST");
                c.setRequestProperty("Content-Type", "application/json");
                c.setDoOutput(true);
                try (OutputStream out = c.getOutputStream()) {
                    out.write(body.toString().getBytes(StandardCharsets.UTF_8));
                }
            }
            int status = c.getResponseCode();
            if (status >= 200 && status < 300) {
                if (telemetry && !enroll && !pending && status == 200) {
                    failures = 0;
                    state.put("reported", "true");
                }
                telemetry = "1".equals(c.getHeaderField("X-Tablet-Telemetry"));
            }
            if (pending && status == 410) {
                // Expiration is distinct from explicit rejection or revocation (401).
                save(store.edit().clear());
                throw new IOException("Enrollment expired, requesting a new code");
            } else if (!enroll && (status == 401 || status == 410)) {
                save(store.edit().clear().putBoolean("blocked", true));
                state.put("blocked", "true");
            } else if (!enroll && pending && status == 202) {
                state.put("code", store.getString("code", ""));
            } else if (status == (enroll ? 201 : 200)) {
                JSONObject data;
                try (BufferedReader reader = new BufferedReader(new InputStreamReader(c.getInputStream(), StandardCharsets.UTF_8))) {
                    data = new JSONObject(reader.readLine());
                }
                if (enroll) {
                    String code = data.getString("code");
                    save(store.edit().clear().putString("token", data.getString("token")).putString("code", code));
                    state.put("code", code);
                } else {
                    if (!app.equals(data.getString("app"))) throw new IOException("Wrong application");
                    state.put("reload", data.optString("reload", ""));
                    state.put("apk", version);
                    state.put("revision", data.getString("revision"));
                    JSONObject options = data.getJSONObject("options");
                    for (String key : new String[]{"interval","server","kiosk","sleep","orientation"}) {
                        state.put(key, options.optString(key, ""));
                    }
                    state.put("device", data.getString("device"));
                    state.put("place", data.getString("profile"));
                    if (pending) save(store.edit().remove("code"));
                }
            } else throw new IOException("Registry HTTP " + status);
            return state;
        } catch (JSONException | RuntimeException e) {
            throw new IOException("Invalid registry response", e);
        } catch (IOException failure) {
            failures = Math.min(100000, failures + 1);
            throw failure;
        } finally {
            c.disconnect();
        }
    }
}
