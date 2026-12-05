package io.skiptrace;

import java.io.File;
import java.lang.instrument.Instrumentation;
import java.net.URL;
import java.util.Enumeration;
import java.util.jar.JarEntry;
import java.util.jar.JarFile;

/**
 * Premain appends this jar to the bootstrap search path and installs the
 * runner transformer. The probe directory is the agent argument
 * ({@code -javaagent:jar=dir}).
 */
public final class Agent {
    private Agent() {}

    public static void premain(String agentArgs, Instrumentation inst) throws Exception {
        if (agentArgs != null) {
            String dir = agentArgs.trim();
            if (dir.length() > 0) {
                System.setProperty("io.skiptrace.probe", dir);
            }
        }
        URL location = Agent.class.getProtectionDomain().getCodeSource().getLocation();
        File file = new File(location.toURI());
        // Parent-first lookup would define every not-yet-loaded class in this
        // jar on the bootstrap loader once the jar is appended. Define the
        // rewriter on the agent loader first. Probe and PlatformIds stay
        // unloaded so test classes resolve the bootstrap copies.
        preload(file);
        inst.appendToBootstrapClassLoaderSearch(new JarFile(file));
        inst.addTransformer(new Transformer(), false);
    }

    private static void preload(File file) throws Exception {
        JarFile jar = new JarFile(file);
        try {
            Enumeration<JarEntry> entries = jar.entries();
            ClassLoader loader = Agent.class.getClassLoader();
            while (entries.hasMoreElements()) {
                String name = entries.nextElement().getName();
                if (!name.endsWith(".class")) {
                    continue;
                }
                if (name.equals("io/skiptrace/Probe.class") || name.equals("io/skiptrace/PlatformIds.class")) {
                    continue;
                }
                String binary = name.substring(0, name.length() - ".class".length()).replace('/', '.');
                Class.forName(binary, false, loader);
            }
        } finally {
            jar.close();
        }
    }
}
