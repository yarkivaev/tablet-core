import com.google.gson.JsonObject;
import io.github.yarkivaev.tablet.Tablet;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;

// Local test harness only. The administrator credential must stay outside the tablet app.
class Smoke {
    public static void main(String[] args) throws Exception {
        URI origin = URI.create(args[0]);
        Tablet client = new Tablet(origin.toURL());
        JsonObject enrollment = client.enroll();
        String token = enrollment.get("token").getAsString();
        if (client.configuration(token) != null) {
            throw new AssertionError("Expected pending enrollment");
        }

        JsonObject assignment = new JsonObject();
        assignment.add("code", enrollment.get("code"));
        assignment.addProperty("profile", "line-a");
        String authorization = "Bearer " + System.getenv("DEMO_ADMIN");
        HttpClient admin = HttpClient.newHttpClient();
        HttpRequest approve = HttpRequest.newBuilder(origin.resolve("/v1/admin/devices/demo-1"))
            .header("Authorization", authorization)
            .PUT(HttpRequest.BodyPublishers.ofString(assignment.toString())).build();
        if (admin.send(approve, HttpResponse.BodyHandlers.discarding()).statusCode() != 204) {
            throw new AssertionError("Approval failed");
        }
        JsonObject config = client.heartbeat(token, "overview", true, "opened");
        if (!config.get("profile").getAsString().equals("line-a")) {
            throw new AssertionError("Wrong profile");
        }
        HttpRequest scrape = HttpRequest.newBuilder(origin.resolve("/metrics"))
            .header("Authorization", authorization).build();
        String metrics = admin.send(scrape, HttpResponse.BodyHandlers.ofString()).body();
        if (!metrics.contains("tablet_online{device=\"demo-1\"} 1")) {
            throw new AssertionError("Missing heartbeat");
        }
        System.out.print(metrics);
    }
}
