package io.skiptrace;

import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;

/**
 * Test entry point: prepend {@code invokestatic io/skiptrace/Probe.start(String)}
 * to a void method that takes one object, so a Go test can see the constant
 * pool gain that reference.
 */
public final class InsertMain {
    private InsertMain() {}

    public static void main(String[] args) throws Exception {
        if (args.length != 3) {
            System.err.println("usage: InsertMain <in.class> <out.class> <method>");
            System.exit(2);
        }
        byte[] input = read(new File(args[0]));
        byte[] output;
        try {
            output = insert(input, args[2]);
        } catch (ClassEditor.EditException failure) {
            System.err.println(failure.getMessage());
            System.exit(1);
            return;
        }
        if (output == null) {
            System.err.println("method not found: " + args[2]);
            System.exit(1);
        }
        write(new File(args[1]), output);
    }

    static byte[] insert(byte[] input, final String methodName) throws ClassEditor.EditException {
        return ClassEditor.transform(input, new ClassEditor.Edit() {
            @Override
            public ClassEditor.Prologue prologue(ClassEditor cp, int access, String name, String descriptor,
                    int maxLocals) throws ClassEditor.EditException {
                if (!methodName.equals(name) || !ClassEditor.singleObjectVoid(descriptor)) {
                    return null;
                }
                int str = cp.stringConst("probe");
                int ref = cp.methodRef("io/skiptrace/Probe", "start", "(Ljava/lang/String;)V", false);
                ClassEditor.Buf code = new ClassEditor.Buf();
                code.ldcW(str);
                code.invokestatic(ref);
                return new ClassEditor.Prologue(code.toByteArray(), 1);
            }
        });
    }

    private static byte[] read(File file) throws IOException {
        FileInputStream in = new FileInputStream(file);
        try {
            byte[] buf = new byte[(int) file.length()];
            int off = 0;
            while (off < buf.length) {
                int n = in.read(buf, off, buf.length - off);
                if (n < 0) {
                    break;
                }
                off += n;
            }
            if (off != buf.length) {
                throw new IOException("short read " + file);
            }
            return buf;
        } finally {
            in.close();
        }
    }

    private static void write(File file, byte[] bytes) throws IOException {
        FileOutputStream out = new FileOutputStream(file);
        try {
            out.write(bytes);
        } finally {
            out.close();
        }
    }
}
