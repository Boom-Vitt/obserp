//go:build linux && !android && (amd64 || arm64)

package etax

import "github.com/ebitengine/purego"

// C_GetFunctionList returns CK_FUNCTION_LIST, the stable v2.x dispatch
// table also returned by v3 modules. Only the prefix through C_Sign is read.
type p11FunctionList struct {
	version   [2]byte
	functions [44]uintptr
}

func openP11Driver(path string) (*p11Driver, error) {
	lib, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, ErrTokenUnavailable
	}
	symbol, err := purego.Dlsym(lib, "C_GetFunctionList")
	if err != nil || symbol == 0 {
		_ = purego.Dlclose(lib)
		return nil, ErrTokenUnavailable
	}
	var getList func(**p11FunctionList) uint
	purego.RegisterFunc(&getList, symbol)
	var list *p11FunctionList
	if getList(&list) != 0 || list == nil || (list.version[0] != 2 && list.version[0] != 3) {
		_ = purego.Dlclose(lib)
		return nil, ErrTokenUnavailable
	}
	d := &p11Driver{}
	var initialize, finalize func(uintptr) uint
	// Zero-based CK_FUNCTION_LIST offsets after CK_VERSION, PKCS #11 §3.6.
	for offset, target := range map[int]any{
		0: &initialize, 1: &finalize, 4: &d.getSlotList, 5: &d.getSlotInfo, 6: &d.getTokenInfo,
		12: &d.openSession, 13: &d.closeSession, 15: &d.getSessionInfo,
		26: &d.findObjectsInit, 27: &d.findObjects, 28: &d.findObjectsFinal,
		42: &d.signInit, 43: &d.sign,
	} {
		addr := list.functions[offset]
		if addr == 0 {
			_ = purego.Dlclose(lib)
			return nil, ErrTokenUnavailable
		}
		purego.RegisterFunc(target, addr)
	}
	// Even CKR_CRYPTOKI_ALREADY_INITIALIZED fails closed: we must not
	// finalize a module initialized by another component.
	if rv := initialize(0); rv != 0 {
		_ = purego.Dlclose(lib)
		return nil, p11BeforeSign(rv)
	}
	d.close = func() error {
		if finalize(0) != 0 || purego.Dlclose(lib) != nil {
			return ErrTokenUnavailable
		}
		return nil
	}
	return d, nil
}
