package io.skiptrace;

import java.io.File;
import java.io.FileOutputStream;

/**
 * Bootstrap probe. Opens one sentinel file per test boundary so strace can
 * see it. This class must not mention JUnit types: transformed runner classes
 * resolve it from the bootstrap classpath.
 */
public final class Probe {
    private Probe() {}

    public static void start(String id) {
        mark(id, ".start");
    }

    public static void end(String id) {
        mark(id, ".end");
    }

    /**
     * Directory is the agent argument (system property {@code io.skiptrace.probe}),
     * then {@code SKIPTRACE_PROBE}, then {@code .skiptrace/probe}.
     */
    static String directory() {
        String prop = System.getProperty("io.skiptrace.probe");
        if (prop != null && prop.length() > 0) {
            return prop;
        }
        String env = System.getenv("SKIPTRACE_PROBE");
        if (env != null && env.length() > 0) {
            return env;
        }
        return ".skiptrace/probe";
    }

    static String sanitize(String id) {
        StringBuilder sb = new StringBuilder(id.length());
        for (int i = 0; i < id.length(); i++) {
            char c = id.charAt(i);
            boolean ok = (c >= 'A' && c <= 'Z')
                    || (c >= 'a' && c <= 'z')
                    || (c >= '0' && c <= '9')
                    || c == '_' || c == '.' || c == '$' || c == '-';
            sb.append(ok ? c : '_');
        }
        return sb.toString();
    }

    private static void mark(String id, String suffix) {
        if (id == null || id.length() == 0) {
            return;
        }
        File folder = new File(directory());
        if (!folder.isDirectory() && !folder.mkdirs() && !folder.isDirectory()) {
            return;
        }
        File sentinel = new File(folder, sanitize(id) + suffix);
        // FileOutputStream's constructor is an open/openat, not a write on an
        // already-open descriptor.
        try (FileOutputStream out = new FileOutputStream(sentinel)) {
            out.write(0);
        } catch (Throwable ignored) {
            // A probe failure must not fail the test.
        }
    }
}
