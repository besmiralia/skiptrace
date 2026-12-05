package io.skiptrace;

/**
 * Builds {@code class__method} for a JUnit Platform test descriptor without
 * naming JUnit types, so this class can live on the bootstrap classpath.
 *
 * <p>The reflected methods were read from the local Platform 1.14.4 jars, not
 * guessed: {@code TestDescriptor.getSource}, {@code java.util.Optional.orElse},
 * and {@code MethodSource.getClassName} / {@code getMethodName}. Sources that
 * are not methods (for example {@code ClassSource}) have no {@code getMethodName}
 * and produce no sentinel. A null method name becomes {@code class}.
 */
public final class PlatformIds {
    private PlatformIds() {}

    public static String id(Object descriptor) {
        if (descriptor == null) {
            return null;
        }
        try {
            Object source = descriptor.getClass().getMethod("getSource").invoke(descriptor);
            if (source == null) {
                return null;
            }
            Object value = source.getClass().getMethod("orElse", Object.class)
                    .invoke(source, new Object[] {null});
            if (value == null) {
                return null;
            }
            Object className = call(value, "getClassName");
            if (!(className instanceof String) || ((String) className).length() == 0) {
                return null;
            }
            Object methodName;
            try {
                methodName = call(value, "getMethodName");
            } catch (NoSuchMethodException notAMethod) {
                return null;
            }
            String method;
            if (methodName == null) {
                method = "class";
            } else if (methodName instanceof String) {
                method = (String) methodName;
            } else {
                return null;
            }
            return (String) className + "__" + method;
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static Object call(Object target, String name) throws Exception {
        return target.getClass().getMethod(name).invoke(target);
    }
}
