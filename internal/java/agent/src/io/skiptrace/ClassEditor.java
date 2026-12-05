package io.skiptrace;

import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;

/**
 * Prepends a straight-line prologue to a method's Code attribute and shifts
 * exception-table and stack-map offsets. Methods whose code attributes are not
 * a shape this understands are left untouched by the caller (the editor throws
 * {@link EditException} and the transformer returns the original bytes).
 */
final class ClassEditor {
    static final class EditException extends Exception {
        EditException(String message) {
            super(message);
        }
    }

    static final class Prologue {
        final byte[] code;
        final int maxStack;

        Prologue(byte[] code, int maxStack) {
            this.code = code;
            this.maxStack = maxStack;
        }
    }

    /** Returns a prologue for this method, or null to leave the method alone. */
    interface Edit {
        Prologue prologue(ClassEditor cp, int access, String name, String descriptor, int maxLocals)
                throws EditException;
    }

    private static final class Entry {
        final int tag;
        final byte[] raw;

        Entry(int tag, byte[] raw) {
            this.tag = tag;
            this.raw = raw;
        }
    }

    private final ArrayList<Entry> entries = new ArrayList<Entry>();

    static byte[] transform(byte[] input, Edit edit) throws EditException {
        return new ClassEditor().apply(input, edit);
    }

    private byte[] apply(byte[] input, Edit edit) throws EditException {
        Reader in = new Reader(input);
        int magic = in.u4();
        if (magic != 0xCAFEBABE) {
            throw new EditException("not a class file");
        }
        int minor = in.u2();
        int major = in.u2();
        parsePool(in);
        byte[] tail = in.rest();
        boolean[] matched = new boolean[1];
        byte[] newTail = rewriteTail(tail, edit, matched);
        if (!matched[0]) {
            return null;
        }
        Buf out = new Buf();
        out.u4(0xCAFEBABE);
        out.u2(minor);
        out.u2(major);
        writePool(out);
        out.bytes(newTail);
        return out.toByteArray();
    }

    private void parsePool(Reader in) throws EditException {
        int count = in.u2();
        entries.add(null);
        for (int i = 1; i < count; i++) {
            int tag = in.u1();
            byte[] raw;
            if (tag == 1) {
                int len = in.u2();
                byte[] body = in.bytes(len);
                raw = new byte[2 + len];
                raw[0] = (byte) (len >> 8);
                raw[1] = (byte) len;
                System.arraycopy(body, 0, raw, 2, len);
            } else {
                raw = in.bytes(payloadSize(tag));
            }
            entries.add(new Entry(tag, raw));
            if (tag == 5 || tag == 6) {
                entries.add(null);
                i++;
            }
        }
        if (entries.size() != count) {
            throw new EditException("constant pool size mismatch");
        }
    }

    private static int payloadSize(int tag) throws EditException {
        switch (tag) {
            case 7:
            case 8:
            case 16:
            case 19:
            case 20:
                return 2;
            case 15:
                return 3;
            case 3:
            case 4:
            case 9:
            case 10:
            case 11:
            case 12:
            case 17:
            case 18:
                return 4;
            case 5:
            case 6:
                return 8;
            default:
                throw new EditException("unknown constant pool tag " + tag);
        }
    }

    private void writePool(Buf out) {
        out.u2(entries.size());
        for (int i = 1; i < entries.size(); i++) {
            Entry e = entries.get(i);
            if (e == null) {
                continue;
            }
            out.u1(e.tag);
            out.bytes(e.raw);
        }
    }

    private byte[] rewriteTail(byte[] tail, Edit edit, boolean[] matched) throws EditException {
        Reader in = new Reader(tail);
        Buf out = new Buf();
        out.u2(in.u2());
        out.u2(in.u2());
        out.u2(in.u2());
        int ifaceCount = in.u2();
        out.u2(ifaceCount);
        out.bytes(in.bytes(ifaceCount * 2));
        int fieldCount = in.u2();
        out.u2(fieldCount);
        for (int i = 0; i < fieldCount; i++) {
            copyMember(in, out);
        }
        int methodCount = in.u2();
        out.u2(methodCount);
        for (int i = 0; i < methodCount; i++) {
            rewriteMethod(in, out, edit, matched);
        }
        out.bytes(in.rest());
        return out.toByteArray();
    }

    private void copyMember(Reader in, Buf out) throws EditException {
        int start = in.p;
        skipMember(in);
        out.bytes(Arrays.copyOfRange(in.b, start, in.p));
    }

    private void skipMember(Reader in) throws EditException {
        in.u2();
        in.u2();
        in.u2();
        int n = in.u2();
        for (int i = 0; i < n; i++) {
            in.u2();
            int len = in.u4();
            in.skip(len);
        }
    }

    private void rewriteMethod(Reader in, Buf out, Edit edit, boolean[] matched) throws EditException {
        int start = in.p;
        int access = in.u2();
        int nameIndex = in.u2();
        int descIndex = in.u2();
        int attrCount = in.u2();
        int[] attrNames = new int[attrCount];
        byte[][] attrInfos = new byte[attrCount][];
        for (int i = 0; i < attrCount; i++) {
            attrNames[i] = in.u2();
            attrInfos[i] = in.bytes(in.u4());
        }
        String name = utf(nameIndex);
        String desc = utf(descIndex);
        int codeAt = -1;
        for (int i = 0; i < attrCount; i++) {
            if ("Code".equals(utf(attrNames[i]))) {
                codeAt = i;
                break;
            }
        }
        Prologue prologue = null;
        if (codeAt >= 0) {
            int maxLocals = maxLocals(attrInfos[codeAt]);
            prologue = edit.prologue(this, access, name, desc, maxLocals);
        } else {
            // Abstract or native. Ask the edit anyway so a targeted method with
            // no code fails closed instead of being silently skipped.
            prologue = edit.prologue(this, access, name, desc, 0);
            if (prologue != null) {
                throw new EditException(name + desc + " has no Code attribute");
            }
        }
        if (prologue == null) {
            out.bytes(Arrays.copyOfRange(in.b, start, in.p));
            return;
        }
        matched[0] = true;
        attrInfos[codeAt] = prependCode(attrInfos[codeAt], prologue);
        out.u2(access);
        out.u2(nameIndex);
        out.u2(descIndex);
        out.u2(attrCount);
        for (int i = 0; i < attrCount; i++) {
            out.u2(attrNames[i]);
            out.u4(attrInfos[i].length);
            out.bytes(attrInfos[i]);
        }
    }

    private static int maxLocals(byte[] codeAttr) throws EditException {
        Reader in = new Reader(codeAttr);
        in.u2();
        return in.u2();
    }

    private byte[] prependCode(byte[] codeAttr, Prologue prologue) throws EditException {
        if (prologue.code.length == 0) {
            throw new EditException("empty prologue");
        }
        Reader in = new Reader(codeAttr);
        int maxStack = in.u2();
        int maxLocals = in.u2();
        int codeLength = in.u4();
        byte[] code = in.bytes(codeLength);
        int excCount = in.u2();
        byte[] exc = in.bytes(excCount * 8);
        int attrCount = in.u2();
        int[] names = new int[attrCount];
        byte[][] infos = new byte[attrCount][];
        for (int i = 0; i < attrCount; i++) {
            names[i] = in.u2();
            infos[i] = in.bytes(in.u4());
        }
        if (in.remaining() != 0) {
            throw new EditException("trailing bytes in Code attribute");
        }
        int added = prologue.code.length;
        int newLen = codeLength + added;
        if (newLen > 65535) {
            throw new EditException("code exceeds u2 offsets");
        }
        for (int i = 0; i < attrCount; i++) {
            String attr = utf(names[i]);
            if ("LineNumberTable".equals(attr) || "LocalVariableTable".equals(attr)
                    || "LocalVariableTypeTable".equals(attr)) {
                infos[i] = shiftPcTable(infos[i], added, "LineNumberTable".equals(attr) ? 4 : 10);
            } else if ("StackMapTable".equals(attr)) {
                infos[i] = shiftStackMap(infos[i], added);
            } else {
                throw new EditException("unsupported Code attribute " + attr);
            }
        }
        Buf out = new Buf();
        int stack = maxStack > prologue.maxStack ? maxStack : prologue.maxStack;
        out.u2(stack);
        out.u2(maxLocals);
        out.u4(newLen);
        out.bytes(prologue.code);
        out.bytes(code);
        out.u2(excCount);
        out.bytes(shiftExceptions(exc, added));
        out.u2(attrCount);
        for (int i = 0; i < attrCount; i++) {
            out.u2(names[i]);
            out.u4(infos[i].length);
            out.bytes(infos[i]);
        }
        return out.toByteArray();
    }

    /** LineNumberTable entries are 4 bytes; local-variable entries are 10. */
    private static byte[] shiftPcTable(byte[] info, int added, int entrySize) throws EditException {
        Reader in = new Reader(info);
        int n = in.u2();
        if (in.remaining() != n * entrySize) {
            throw new EditException("pc table length");
        }
        Buf out = new Buf();
        out.u2(n);
        for (int i = 0; i < n; i++) {
            int start = in.u2() + added;
            if (start > 65535) {
                throw new EditException("pc overflow");
            }
            out.u2(start);
            out.bytes(in.bytes(entrySize - 2));
        }
        return out.toByteArray();
    }

    private static byte[] shiftExceptions(byte[] exc, int added) throws EditException {
        if (exc.length % 8 != 0) {
            throw new EditException("exception table");
        }
        byte[] out = Arrays.copyOf(exc, exc.length);
        for (int i = 0; i < out.length; i += 8) {
            for (int slot = 0; slot < 3; slot++) {
                int at = i + slot * 2;
                int pc = ((out[at] & 0xff) << 8) | (out[at + 1] & 0xff);
                pc += added;
                if (pc > 65535) {
                    throw new EditException("exception pc overflow");
                }
                out[at] = (byte) (pc >> 8);
                out[at + 1] = (byte) pc;
            }
        }
        return out;
    }

    private byte[] shiftStackMap(byte[] info, int added) throws EditException {
        Reader in = new Reader(info);
        int count = in.u2();
        Buf out = new Buf();
        out.u2(count);
        for (int i = 0; i < count; i++) {
            Frame frame = parseFrame(in);
            bumpUninitialized(frame, added);
            if (i == 0) {
                long delta = (long) frame.offsetDelta + added;
                if (delta > 65535) {
                    throw new EditException("stack map offset overflow");
                }
                frame.offsetDelta = (int) delta;
            }
            writeFrame(out, frame);
        }
        if (in.remaining() != 0) {
            throw new EditException("trailing bytes in StackMapTable");
        }
        return out.toByteArray();
    }

    private static final class TypeInfo {
        int tag;
        int extra;
    }

    private static final class Frame {
        static final int SAME = 0;
        static final int SAME1 = 1;
        static final int CHOP = 2;
        static final int APPEND = 3;
        static final int FULL = 4;

        int kind;
        int offsetDelta;
        int chop;
        TypeInfo[] locals = new TypeInfo[0];
        TypeInfo[] stack = new TypeInfo[0];
    }

    private Frame parseFrame(Reader in) throws EditException {
        int tag = in.u1();
        Frame frame = new Frame();
        if (tag <= 63) {
            frame.kind = Frame.SAME;
            frame.offsetDelta = tag;
        } else if (tag <= 127) {
            frame.kind = Frame.SAME1;
            frame.offsetDelta = tag - 64;
            frame.stack = new TypeInfo[] {parseType(in)};
        } else if (tag == 247) {
            frame.kind = Frame.SAME1;
            frame.offsetDelta = in.u2();
            frame.stack = new TypeInfo[] {parseType(in)};
        } else if (tag >= 248 && tag <= 250) {
            frame.kind = Frame.CHOP;
            frame.chop = 251 - tag;
            frame.offsetDelta = in.u2();
        } else if (tag == 251) {
            frame.kind = Frame.SAME;
            frame.offsetDelta = in.u2();
        } else if (tag >= 252 && tag <= 254) {
            frame.kind = Frame.APPEND;
            frame.offsetDelta = in.u2();
            int n = tag - 251;
            frame.locals = new TypeInfo[n];
            for (int i = 0; i < n; i++) {
                frame.locals[i] = parseType(in);
            }
        } else if (tag == 255) {
            frame.kind = Frame.FULL;
            frame.offsetDelta = in.u2();
            int nLocals = in.u2();
            frame.locals = new TypeInfo[nLocals];
            for (int i = 0; i < nLocals; i++) {
                frame.locals[i] = parseType(in);
            }
            int nStack = in.u2();
            frame.stack = new TypeInfo[nStack];
            for (int i = 0; i < nStack; i++) {
                frame.stack[i] = parseType(in);
            }
        } else {
            throw new EditException("unknown stack map frame " + tag);
        }
        return frame;
    }

    private TypeInfo parseType(Reader in) throws EditException {
        TypeInfo t = new TypeInfo();
        t.tag = in.u1();
        if (t.tag >= 0 && t.tag <= 6) {
            return t;
        }
        if (t.tag == 7 || t.tag == 8) {
            t.extra = in.u2();
            return t;
        }
        throw new EditException("unknown verification type " + t.tag);
    }

    private static void bumpUninitialized(Frame frame, int added) throws EditException {
        bumpAll(frame.locals, added);
        bumpAll(frame.stack, added);
    }

    private static void bumpAll(TypeInfo[] types, int added) throws EditException {
        for (int i = 0; i < types.length; i++) {
            if (types[i].tag == 8) {
                int off = types[i].extra + added;
                if (off > 65535) {
                    throw new EditException("uninitialized offset overflow");
                }
                types[i].extra = off;
            }
        }
    }

    private static void writeFrame(Buf out, Frame frame) {
        switch (frame.kind) {
            case Frame.SAME:
                if (frame.offsetDelta <= 63) {
                    out.u1(frame.offsetDelta);
                } else {
                    out.u1(251);
                    out.u2(frame.offsetDelta);
                }
                break;
            case Frame.SAME1:
                if (frame.offsetDelta <= 63) {
                    out.u1(64 + frame.offsetDelta);
                } else {
                    out.u1(247);
                    out.u2(frame.offsetDelta);
                }
                writeType(out, frame.stack[0]);
                break;
            case Frame.CHOP:
                out.u1(251 - frame.chop);
                out.u2(frame.offsetDelta);
                break;
            case Frame.APPEND:
                out.u1(251 + frame.locals.length);
                out.u2(frame.offsetDelta);
                for (int i = 0; i < frame.locals.length; i++) {
                    writeType(out, frame.locals[i]);
                }
                break;
            case Frame.FULL:
                out.u1(255);
                out.u2(frame.offsetDelta);
                out.u2(frame.locals.length);
                for (int i = 0; i < frame.locals.length; i++) {
                    writeType(out, frame.locals[i]);
                }
                out.u2(frame.stack.length);
                for (int i = 0; i < frame.stack.length; i++) {
                    writeType(out, frame.stack[i]);
                }
                break;
            default:
                throw new IllegalStateException("frame");
        }
    }

    private static void writeType(Buf out, TypeInfo t) {
        out.u1(t.tag);
        if (t.tag == 7 || t.tag == 8) {
            out.u2(t.extra);
        }
    }

    int utf8(String value) throws EditException {
        byte[] body = value.getBytes(StandardCharsets.UTF_8);
        if (body.length > 65535) {
            throw new EditException("utf8 too long");
        }
        for (int i = 1; i < entries.size(); i++) {
            Entry e = entries.get(i);
            if (e == null || e.tag != 1) {
                continue;
            }
            int len = ((e.raw[0] & 0xff) << 8) | (e.raw[1] & 0xff);
            if (len == body.length && rawEquals(e.raw, 2, body)) {
                return i;
            }
        }
        byte[] raw = new byte[2 + body.length];
        raw[0] = (byte) (body.length >> 8);
        raw[1] = (byte) body.length;
        System.arraycopy(body, 0, raw, 2, body.length);
        return add(1, raw);
    }

    private String utf(int index) throws EditException {
        if (index <= 0 || index >= entries.size()) {
            throw new EditException("bad utf8 index " + index);
        }
        Entry e = entries.get(index);
        if (e == null || e.tag != 1) {
            throw new EditException("not utf8 at " + index);
        }
        int len = ((e.raw[0] & 0xff) << 8) | (e.raw[1] & 0xff);
        return new String(e.raw, 2, len, StandardCharsets.UTF_8);
    }

    int classRef(String internalName) throws EditException {
        int name = utf8(internalName);
        for (int i = 1; i < entries.size(); i++) {
            Entry e = entries.get(i);
            if (e != null && e.tag == 7 && u2(e.raw, 0) == name) {
                return i;
            }
        }
        return add(7, u2bytes(name));
    }

    int stringConst(String value) throws EditException {
        int utf = utf8(value);
        for (int i = 1; i < entries.size(); i++) {
            Entry e = entries.get(i);
            if (e != null && e.tag == 8 && u2(e.raw, 0) == utf) {
                return i;
            }
        }
        return add(8, u2bytes(utf));
    }

    int methodRef(String owner, String name, String descriptor, boolean iface) throws EditException {
        int cls = classRef(owner);
        int nat = nameAndType(name, descriptor);
        int tag = iface ? 11 : 10;
        for (int i = 1; i < entries.size(); i++) {
            Entry e = entries.get(i);
            if (e != null && e.tag == tag && u2(e.raw, 0) == cls && u2(e.raw, 2) == nat) {
                return i;
            }
        }
        byte[] raw = new byte[4];
        raw[0] = (byte) (cls >> 8);
        raw[1] = (byte) cls;
        raw[2] = (byte) (nat >> 8);
        raw[3] = (byte) nat;
        return add(tag, raw);
    }

    private int nameAndType(String name, String descriptor) throws EditException {
        int n = utf8(name);
        int d = utf8(descriptor);
        for (int i = 1; i < entries.size(); i++) {
            Entry e = entries.get(i);
            if (e != null && e.tag == 12 && u2(e.raw, 0) == n && u2(e.raw, 2) == d) {
                return i;
            }
        }
        byte[] raw = new byte[4];
        raw[0] = (byte) (n >> 8);
        raw[1] = (byte) n;
        raw[2] = (byte) (d >> 8);
        raw[3] = (byte) d;
        return add(12, raw);
    }

    private int add(int tag, byte[] raw) throws EditException {
        int index = entries.size();
        entries.add(new Entry(tag, raw));
        if (tag == 5 || tag == 6) {
            entries.add(null);
        }
        if (entries.size() > 65535) {
            throw new EditException("constant pool full");
        }
        return index;
    }

    private static boolean rawEquals(byte[] raw, int off, byte[] body) {
        if (off < 0 || body.length > raw.length - off) {
            return false;
        }
        for (int i = 0; i < body.length; i++) {
            if (raw[off + i] != body[i]) {
                return false;
            }
        }
        return true;
    }

    private static int u2(byte[] raw, int at) {
        return ((raw[at] & 0xff) << 8) | (raw[at + 1] & 0xff);
    }

    private static byte[] u2bytes(int v) {
        return new byte[] {(byte) (v >> 8), (byte) v};
    }

    static int argSlot(int access) {
        return (access & 0x0008) != 0 ? 0 : 1;
    }

    static boolean singleObjectVoid(String descriptor) {
        if (descriptor == null || !descriptor.startsWith("(L") || !descriptor.endsWith(")V")) {
            return false;
        }
        return descriptor.indexOf(';') == descriptor.length() - 3;
    }

    static final class Buf {
        private byte[] b = new byte[64];
        private int n;

        void u1(int v) {
            ensure(1);
            b[n++] = (byte) v;
        }

        void u2(int v) {
            ensure(2);
            b[n++] = (byte) (v >> 8);
            b[n++] = (byte) v;
        }

        void u4(int v) {
            ensure(4);
            b[n++] = (byte) (v >> 24);
            b[n++] = (byte) (v >> 16);
            b[n++] = (byte) (v >> 8);
            b[n++] = (byte) v;
        }

        void bytes(byte[] src) {
            ensure(src.length);
            System.arraycopy(src, 0, b, n, src.length);
            n += src.length;
        }

        void aload(int slot) throws EditException {
            if (slot == 0) {
                u1(0x2a);
            } else if (slot == 1) {
                u1(0x2b);
            } else if (slot == 2) {
                u1(0x2c);
            } else if (slot == 3) {
                u1(0x2d);
            } else if (slot >= 0 && slot < 256) {
                u1(0x19);
                u1(slot);
            } else {
                throw new EditException("bad local " + slot);
            }
        }

        void ldcW(int index) {
            u1(0x13);
            u2(index);
        }

        void invokevirtual(int index) {
            u1(0xb6);
            u2(index);
        }

        void invokestatic(int index) {
            u1(0xb8);
            u2(index);
        }

        byte[] toByteArray() {
            return Arrays.copyOf(b, n);
        }

        private void ensure(int more) {
            if (n + more <= b.length) {
                return;
            }
            int size = b.length * 2;
            while (size < n + more) {
                size *= 2;
            }
            b = Arrays.copyOf(b, size);
        }
    }

    private static final class Reader {
        final byte[] b;
        int p;

        Reader(byte[] b) {
            this.b = b;
        }

        int u1() throws EditException {
            need(1);
            return b[p++] & 0xff;
        }

        int u2() throws EditException {
            need(2);
            int v = ((b[p] & 0xff) << 8) | (b[p + 1] & 0xff);
            p += 2;
            return v;
        }

        int u4() throws EditException {
            need(4);
            int v = ((b[p] & 0xff) << 24) | ((b[p + 1] & 0xff) << 16)
                    | ((b[p + 2] & 0xff) << 8) | (b[p + 3] & 0xff);
            p += 4;
            return v;
        }

        byte[] bytes(int len) throws EditException {
            if (len < 0) {
                throw new EditException("negative length");
            }
            need(len);
            byte[] out = Arrays.copyOfRange(b, p, p + len);
            p += len;
            return out;
        }

        void skip(int len) throws EditException {
            need(len);
            p += len;
        }

        byte[] rest() {
            return Arrays.copyOfRange(b, p, b.length);
        }

        int remaining() {
            return b.length - p;
        }

        private void need(int len) throws EditException {
            if (p < 0 || len < 0 || p + len > b.length) {
                throw new EditException("truncated class file");
            }
        }
    }
}
