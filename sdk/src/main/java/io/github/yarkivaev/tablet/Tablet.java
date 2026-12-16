package io.github.yarkivaev.tablet;

import com.google.gson.JsonObject;
import com.google.gson.JsonParser;
import java.io.IOException;
import java.io.InputStreamReader;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;

/** Blocking transport. Call from a worker thread. Credentials belong to the host app. */
public final class Tablet {
    private final URL base;

    public Tablet(URL base) {
        if (!"https".equals(base.getProtocol()) && !("http".equals(base.getProtocol())
                && ("127.0.0.1".equals(base.getHost()) || "10.0.2.2".equals(base.getHost())))) {
            throw new IllegalArgumentException("Use HTTPS outside local development");
        }
        this.base = base;
    }

    /** Store the token privately. Only show the code to the operator. */
    public JsonObject enroll() throws IOException {
        return request("enroll", null, new JsonObject());
    }

    /** Returns null while waiting for administrator approval. */
    public JsonObject configuration(String token) throws IOException {
        return request("me", token, null);
    }

    /** Returns the latest configuration, or null while awaiting approval. */
    public JsonObject heartbeat(String token, String screen, boolean responsive, String action)
            throws IOException {
        JsonObject sample = new JsonObject();
        sample.addProperty("screen", screen);
        sample.addProperty("responsive", responsive);
        if (action != null) {
            sample.addProperty("action", action);
        }
        return request("heartbeat", token, sample);
    }

    private JsonObject request(String path, String token, JsonObject body) throws IOException {
        HttpURLConnection connection = (HttpURLConnection) new URL(base, "/v1/" + path).openConnection();
        try {
            connection.setInstanceFollowRedirects(false);
            connection.setConnectTimeout(5000);
            connection.setReadTimeout(5000);
            if (token != null) {
                connection.setRequestProperty("Authorization", "Bearer " + token);
            }
            if (body != null) {
                connection.setRequestMethod("POST");
                connection.setRequestProperty("Content-Type", "application/json");
                connection.setDoOutput(true);
                try (OutputStream stream = connection.getOutputStream()) {
                    stream.write(body.toString().getBytes(StandardCharsets.UTF_8));
                }
            }
            int status = connection.getResponseCode();
            if (status == 202) {
                return null;
            }
            if (status != 200 && status != 201) {
                throw new Failure(status);
            }
            try (InputStreamReader input = new InputStreamReader(
                    connection.getInputStream(), StandardCharsets.UTF_8)) {
                return JsonParser.parseReader(input).getAsJsonObject();
            } catch (RuntimeException error) {
                throw new IOException("Invalid tablet response", error);
            }
        } finally {
            connection.disconnect();
        }
    }

    public static final class Failure extends IOException {
        public final int status;

        private Failure(int status) {
            super("Tablet API returned HTTP " + status);
            this.status = status;
        }
    }
}
