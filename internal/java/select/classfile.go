package javaselect

import (
	"encoding/binary"
	"fmt"
	"sort"
	"strings"
)

const (
	accPrivate = 0x0002
	accStatic  = 0x0008
)

const (
	cpUtf8               = 1
	cpInteger            = 3
	cpFloat              = 4
	cpLong               = 5
	cpDouble             = 6
	cpClass              = 7
	cpString             = 8
	cpFieldref           = 9
	cpMethodref          = 10
	cpInterfaceMethodref = 11
	cpNameAndType        = 12
	cpMethodHandle       = 15
	cpMethodType         = 16
	cpDynamic            = 17
	cpInvokeDynamic      = 18
	cpModule             = 19
	cpPackage            = 20
)

// classInfo is the constant-pool view Slice needs. SourceFile is read only as a
// check; a mismatch with the mapped path does not change the result.
type classInfo struct {
	refs       []MethodRef
	flags      map[string]uint16
	reflective bool
	sourceFile string
	thisClass  string
}

type cpEntry struct {
	tag       byte
	utf       string
	nameIdx   uint16
	descIdx   uint16
	classIdx  uint16
	natIdx    uint16
	refKind   byte
	refIdx    uint16
	bootstrap uint16
}

type cursor struct {
	b   []byte
	i   int
	err error
}

func (c *cursor) need(n int) bool {
	if c.err != nil {
		return false
	}
	if n < 0 || c.i+n > len(c.b) {
		c.err = fmt.Errorf("select: class file truncated")
		return false
	}
	return true
}

func (c *cursor) u1() byte {
	if !c.need(1) {
		return 0
	}
	v := c.b[c.i]
	c.i++
	return v
}

func (c *cursor) u2() uint16 {
	if !c.need(2) {
		return 0
	}
	v := binary.BigEndian.Uint16(c.b[c.i:])
	c.i += 2
	return v
}

func (c *cursor) u4() uint32 {
	if !c.need(4) {
		return 0
	}
	v := binary.BigEndian.Uint32(c.b[c.i:])
	c.i += 4
	return v
}

func (c *cursor) skip(n int) {
	if !c.need(n) {
		return
	}
	c.i += n
}

// ParseConstantPool reads method references and method access flags from a
// class file. refs includes Methodref, InterfaceMethodref, and MethodHandle
// targets that point at a method. flags is keyed by "pkg.Class.method" and,
// when several overloads share a name, keeps the flags that select more tests
// (a non-private instance method wins over a private or static overload).
// reflective is true when the pool mentions java/lang/reflect/Method,
// java/lang/Class.forName, getDeclaredMethod, getMethod, java/lang/invoke/MethodHandles,
// or an invokedynamic whose name is not a resolvable Utf8 constant.
func ParseConstantPool(classBytes []byte) (refs []MethodRef, flags map[string]uint16, reflective bool, err error) {
	info, err := parseClass(classBytes)
	if err != nil {
		return nil, nil, false, err
	}
	if info.refs == nil {
		info.refs = []MethodRef{}
	}
	if info.flags == nil {
		info.flags = map[string]uint16{}
	}
	return info.refs, info.flags, info.reflective, nil
}

func parseClass(classBytes []byte) (classInfo, error) {
	var info classInfo
	c := &cursor{b: classBytes}
	if c.u4() != 0xCAFEBABE {
		if c.err != nil {
			return info, c.err
		}
		return info, fmt.Errorf("select: bad class magic")
	}
	_ = c.u2() // minor
	_ = c.u2() // major
	count := int(c.u2())
	if c.err != nil {
		return info, c.err
	}
	if count < 1 {
		return info, fmt.Errorf("select: empty constant pool")
	}
	cp := make([]cpEntry, count)
	for i := 1; i < count; i++ {
		tag := c.u1()
		if c.err != nil {
			return info, c.err
		}
		e := cpEntry{tag: tag}
		switch tag {
		case cpUtf8:
			n := int(c.u2())
			if !c.need(n) {
				return info, c.err
			}
			e.utf = string(c.b[c.i : c.i+n])
			c.i += n
		case cpInteger, cpFloat:
			c.skip(4)
		case cpLong, cpDouble:
			c.skip(8)
			i++
		case cpClass, cpString, cpMethodType, cpModule, cpPackage:
			e.nameIdx = c.u2()
		case cpFieldref, cpMethodref, cpInterfaceMethodref:
			e.classIdx = c.u2()
			e.natIdx = c.u2()
		case cpNameAndType:
			e.nameIdx = c.u2()
			e.descIdx = c.u2()
		case cpMethodHandle:
			e.refKind = c.u1()
			e.refIdx = c.u2()
		case cpDynamic, cpInvokeDynamic:
			e.bootstrap = c.u2()
			e.natIdx = c.u2()
		default:
			return info, fmt.Errorf("select: unknown constant pool tag %d", tag)
		}
		if c.err != nil {
			return info, c.err
		}
		cp[i] = e
	}

	utf := func(idx uint16) (string, bool) {
		if int(idx) <= 0 || int(idx) >= len(cp) || cp[idx].tag != cpUtf8 {
			return "", false
		}
		return cp[idx].utf, true
	}
	className := func(idx uint16) (string, bool) {
		if int(idx) <= 0 || int(idx) >= len(cp) || cp[idx].tag != cpClass {
			return "", false
		}
		return utf(cp[idx].nameIdx)
	}
	nat := func(idx uint16) (name, desc string, ok bool) {
		if int(idx) <= 0 || int(idx) >= len(cp) || cp[idx].tag != cpNameAndType {
			return "", "", false
		}
		name, ok = utf(cp[idx].nameIdx)
		if !ok {
			return "", "", false
		}
		desc, ok = utf(cp[idx].descIdx)
		return name, desc, ok
	}

	refSet := map[MethodRef]struct{}{}
	addRef := func(owner, name, desc string) {
		if owner == "" || name == "" {
			return
		}
		refSet[MethodRef{Owner: owner, Name: name, Desc: desc}] = struct{}{}
	}
	addFromMember := func(idx uint16) error {
		if int(idx) <= 0 || int(idx) >= len(cp) {
			return fmt.Errorf("select: bad ref index")
		}
		e := cp[idx]
		if e.tag != cpMethodref && e.tag != cpInterfaceMethodref && e.tag != cpFieldref {
			return fmt.Errorf("select: method handle target is not a ref")
		}
		if e.tag == cpFieldref {
			return nil
		}
		owner, ok := className(e.classIdx)
		if !ok {
			return fmt.Errorf("select: unresolved method owner")
		}
		name, desc, ok := nat(e.natIdx)
		if !ok {
			return fmt.Errorf("select: unresolved method name")
		}
		addRef(owner, name, desc)
		return nil
	}

	for i := 1; i < len(cp); i++ {
		e := cp[i]
		switch e.tag {
		case cpUtf8:
			if utfReflective(e.utf) {
				info.reflective = true
			}
		case cpMethodref, cpInterfaceMethodref:
			if err := addFromMember(uint16(i)); err != nil {
				return info, err
			}
		case cpMethodHandle:
			if e.refKind >= 5 && e.refKind <= 9 {
				if err := addFromMember(e.refIdx); err != nil {
					return info, err
				}
			}
		case cpInvokeDynamic:
			name, _, ok := nat(e.natIdx)
			if !ok || name == "" {
				info.reflective = true
			}
		}
	}
	for ref := range refSet {
		if refReflective(ref) {
			info.reflective = true
			break
		}
	}

	_ = c.u2() // class access flags
	thisIdx := c.u2()
	_ = c.u2() // super
	if c.err != nil {
		return info, c.err
	}
	thisName, ok := className(thisIdx)
	if !ok {
		return info, fmt.Errorf("select: unresolved this_class")
	}
	info.thisClass = thisName
	dotted := strings.ReplaceAll(thisName, "/", ".")

	if err := skipIndexTable(c); err != nil { // interfaces
		return info, err
	}
	if err := skipMembers(c); err != nil { // fields
		return info, err
	}
	flags, err := readMethods(c, cp, utf, dotted)
	if err != nil {
		return info, err
	}
	info.flags = flags

	nAttr := int(c.u2())
	if c.err != nil {
		return info, c.err
	}
	for i := 0; i < nAttr; i++ {
		nameIdx := c.u2()
		blen := int(c.u4())
		if c.err != nil {
			return info, c.err
		}
		if !c.need(blen) {
			return info, c.err
		}
		name, _ := utf(nameIdx)
		// SourceFile is recorded and then ignored by the path mapper.
		if name == "SourceFile" && blen >= 2 {
			sfIdx := binary.BigEndian.Uint16(c.b[c.i:])
			info.sourceFile, _ = utf(sfIdx)
		}
		c.i += blen
	}
	if c.err != nil {
		return info, c.err
	}

	info.refs = make([]MethodRef, 0, len(refSet))
	for ref := range refSet {
		info.refs = append(info.refs, ref)
	}
	sort.Slice(info.refs, func(i, j int) bool {
		if info.refs[i].Owner != info.refs[j].Owner {
			return info.refs[i].Owner < info.refs[j].Owner
		}
		if info.refs[i].Name != info.refs[j].Name {
			return info.refs[i].Name < info.refs[j].Name
		}
		return info.refs[i].Desc < info.refs[j].Desc
	})
	return info, nil
}

func skipIndexTable(c *cursor) error {
	n := int(c.u2())
	if c.err != nil {
		return c.err
	}
	c.skip(n * 2)
	return c.err
}

func skipMembers(c *cursor) error {
	n := int(c.u2())
	if c.err != nil {
		return c.err
	}
	for i := 0; i < n; i++ {
		_ = c.u2()
		_ = c.u2()
		_ = c.u2()
		if err := skipAttrs(c); err != nil {
			return err
		}
	}
	return c.err
}

func skipAttrs(c *cursor) error {
	nAttr := int(c.u2())
	if c.err != nil {
		return c.err
	}
	for a := 0; a < nAttr; a++ {
		_ = c.u2()
		blen := int(c.u4())
		if c.err != nil {
			return c.err
		}
		c.skip(blen)
		if c.err != nil {
			return c.err
		}
	}
	return nil
}

func readMethods(c *cursor, cp []cpEntry, utf func(uint16) (string, bool), dotted string) (map[string]uint16, error) {
	n := int(c.u2())
	if c.err != nil {
		return nil, c.err
	}
	flags := map[string]uint16{}
	for i := 0; i < n; i++ {
		access := c.u2()
		nameIdx := c.u2()
		_ = c.u2() // descriptor
		if c.err != nil {
			return nil, c.err
		}
		name, ok := utf(nameIdx)
		if !ok {
			// Pool lookup does not use the cursor; a bad index is a hard error.
			if int(nameIdx) <= 0 || int(nameIdx) >= len(cp) {
				return nil, fmt.Errorf("select: unresolved method name")
			}
			return nil, fmt.Errorf("select: unresolved method name")
		}
		key := dotted + "." + name
		if prev, exists := flags[key]; exists {
			flags[key] = widerFlags(prev, access)
		} else {
			flags[key] = access
		}
		if err := skipAttrs(c); err != nil {
			return nil, err
		}
	}
	return flags, c.err
}

func utfReflective(s string) bool {
	switch s {
	case "getDeclaredMethod", "getMethod":
		return true
	}
	// java/lang/invoke/MethodHandles also appears as the outer class of
	// MethodHandles$Lookup on every lambda (InnerClasses). That is not a
	// reflective call. A call such as MethodHandles.lookup is a method ref
	// and is handled by refReflective.
	return strings.Contains(s, "java/lang/reflect/Method")
}

func refReflective(ref MethodRef) bool {
	if ref.Owner == "java/lang/Class" && ref.Name == "forName" {
		return true
	}
	if ref.Owner == "java/lang/invoke/MethodHandles" || ref.Owner == "java/lang/reflect/Method" {
		return true
	}
	return ref.Name == "getDeclaredMethod" || ref.Name == "getMethod"
}

// fineGrained is true for private or static methods. Other instance methods
// select every test that opened the class.
func fineGrained(flags uint16) bool {
	return flags&accPrivate != 0 || flags&accStatic != 0
}

// widerFlags keeps the overload that selects more tests.
func widerFlags(a, b uint16) uint16 {
	if fineGrained(a) && !fineGrained(b) {
		return b
	}
	if fineGrained(b) && !fineGrained(a) {
		return a
	}
	return a
}
