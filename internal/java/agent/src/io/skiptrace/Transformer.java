package io.skiptrace;

import java.lang.instrument.ClassFileTransformer;
import java.security.ProtectionDomain;

/**
 * Rewrites JUnit runner classes only. Classes under test are never visited.
 *
 * <p>JUnit 4, read with javap from junit-4.13.2.jar (major version 49):
 * {@code org.junit.runner.notification.RunNotifier.fireTestStarted(Lorg/junit/runner/Description;)V}
 * and {@code fireTestFinished} with the same descriptor. The inserted
 * bytecode calls {@code Description.getClassName} and {@code getMethodName}
 * (also read from that jar). A null method name becomes {@code class} via
 * {@code java.util.Objects.toString}.
 *
 * <p>JUnit Platform 1.x, read with javap from junit-platform-launcher 1.8.2
 * and 1.14.4: {@code org.junit.platform.launcher.core.ExecutionListenerAdapter}
 * {@code executionStarted(Lorg/junit/platform/engine/TestDescriptor;)V} and
 * {@code executionFinished(Lorg/junit/platform/engine/TestDescriptor;Lorg/junit/platform/engine/TestExecutionResult;)V}.
 * {@code EngineExecutionOrchestrator} installs that adapter for every launcher
 * run, and {@code NodeTestTask.execute} calls {@code executionStarted} once per
 * descriptor. The id is taken only when the descriptor's source has both
 * {@code getClassName} and {@code getMethodName}, which {@code MethodSource}
 * does (junit-platform-engine 1.14.4) and {@code ClassSource} does not, so
 * containers do not open a sentinel. Jupiter's
 * {@code org.junit.jupiter.engine.descriptor.TestMethodTestDescriptor.execute}
 * is not rewritten: it is not a Platform class.
 */
final class Transformer implements ClassFileTransformer {
    private static final String JUNIT4 = "org/junit/runner/notification/RunNotifier";
    private static final String JUNIT4_DESC = "(Lorg/junit/runner/Description;)V";
    private static final String PLATFORM = "org/junit/platform/launcher/core/ExecutionListenerAdapter";
    private static final String PLATFORM_START = "(Lorg/junit/platform/engine/TestDescriptor;)V";
    private static final String PLATFORM_END =
            "(Lorg/junit/platform/engine/TestDescriptor;Lorg/junit/platform/engine/TestExecutionResult;)V";

    @Override
    public byte[] transform(ClassLoader loader, String className, Class<?> classBeingRedefined,
            ProtectionDomain protectionDomain, byte[] classfileBuffer) {
        if (classfileBuffer == null || className == null) {
            return null;
        }
        try {
            if (JUNIT4.equals(className)) {
                return orOriginal(className, classfileBuffer, junit4(classfileBuffer));
            }
            if (PLATFORM.equals(className)) {
                return orOriginal(className, classfileBuffer, platform(classfileBuffer));
            }
        } catch (Throwable failure) {
            System.err.println("skiptrace agent: left " + className + " unchanged: " + failure);
            return classfileBuffer;
        }
        return null;
    }

    private static byte[] orOriginal(String className, byte[] original, byte[] edited) {
        if (edited == null) {
            System.err.println("skiptrace agent: left " + className + " unchanged: target methods were absent");
            return original;
        }
        return edited;
    }

    static byte[] junit4(byte[] input) throws ClassEditor.EditException {
        return ClassEditor.transform(input, new ClassEditor.Edit() {
            @Override
            public ClassEditor.Prologue prologue(ClassEditor cp, int access, String name, String descriptor,
                    int maxLocals) throws ClassEditor.EditException {
                if (!JUNIT4_DESC.equals(descriptor)) {
                    return null;
                }
                if ("fireTestStarted".equals(name)) {
                    return descriptionProbe(cp, access, maxLocals, "start");
                }
                if ("fireTestFinished".equals(name)) {
                    return descriptionProbe(cp, access, maxLocals, "end");
                }
                return null;
            }
        });
    }

    static byte[] platform(byte[] input) throws ClassEditor.EditException {
        return ClassEditor.transform(input, new ClassEditor.Edit() {
            @Override
            public ClassEditor.Prologue prologue(ClassEditor cp, int access, String name, String descriptor,
                    int maxLocals) throws ClassEditor.EditException {
                if ("executionStarted".equals(name) && PLATFORM_START.equals(descriptor)) {
                    return platformProbe(cp, access, maxLocals, "start");
                }
                if ("executionFinished".equals(name) && PLATFORM_END.equals(descriptor)) {
                    return platformProbe(cp, access, maxLocals, "end");
                }
                return null;
            }
        });
    }

    /**
     * Straight-line prologue. Stack on entry and exit is empty.
     * {@code aload slot; getClassName; ldc "__"; concat; aload slot; getMethodName;
     * ldc "class"; java.util.Objects.toString; concat; invokestatic Probe.start|end}.
     * Peak stack depth is 3.
     */
    private static ClassEditor.Prologue descriptionProbe(ClassEditor cp, int access, int maxLocals, String which)
            throws ClassEditor.EditException {
        int slot = ClassEditor.argSlot(access);
        if (maxLocals <= slot) {
            throw new ClassEditor.EditException("fireTest method has no argument slot");
        }
        int getClassName = cp.methodRef("org/junit/runner/Description", "getClassName", "()Ljava/lang/String;", false);
        int getMethodName = cp.methodRef("org/junit/runner/Description", "getMethodName", "()Ljava/lang/String;", false);
        int concat = cp.methodRef("java/lang/String", "concat", "(Ljava/lang/String;)Ljava/lang/String;", false);
        int toString = cp.methodRef("java/util/Objects", "toString",
                "(Ljava/lang/Object;Ljava/lang/String;)Ljava/lang/String;", false);
        int underscore = cp.stringConst("__");
        int fallback = cp.stringConst("class");
        int probe = cp.methodRef("io/skiptrace/Probe", which, "(Ljava/lang/String;)V", false);
        ClassEditor.Buf code = new ClassEditor.Buf();
        code.aload(slot);
        code.invokevirtual(getClassName);
        code.ldcW(underscore);
        code.invokevirtual(concat);
        code.aload(slot);
        code.invokevirtual(getMethodName);
        code.ldcW(fallback);
        code.invokestatic(toString);
        code.invokevirtual(concat);
        code.invokestatic(probe);
        return new ClassEditor.Prologue(code.toByteArray(), 3);
    }

    /**
     * {@code aload slot; invokestatic PlatformIds.id; invokestatic Probe.start|end}.
     * {@code id} returns null for containers and {@link Probe} ignores null.
     */
    private static ClassEditor.Prologue platformProbe(ClassEditor cp, int access, int maxLocals, String which)
            throws ClassEditor.EditException {
        int slot = ClassEditor.argSlot(access);
        if (maxLocals <= slot) {
            throw new ClassEditor.EditException("platform hook has no argument slot");
        }
        int id = cp.methodRef("io/skiptrace/PlatformIds", "id", "(Ljava/lang/Object;)Ljava/lang/String;", false);
        int probe = cp.methodRef("io/skiptrace/Probe", which, "(Ljava/lang/String;)V", false);
        ClassEditor.Buf code = new ClassEditor.Buf();
        code.aload(slot);
        code.invokestatic(id);
        code.invokestatic(probe);
        return new ClassEditor.Prologue(code.toByteArray(), 1);
    }
}
