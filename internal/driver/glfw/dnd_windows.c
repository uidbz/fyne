//go:build windows && !no_native_dnd

#define COBJMACROS
#define CINTERFACE
#include "dnd_windows.h"

#include <windows.h>
#include <ole2.h>
#include <shlobj.h>
#include <shobjidl.h>
#include <stdlib.h>
#include <string.h>

#include "_cgo_export.h"

static int oleReady;
static IDropTargetHelper *targetHelper; // shows the source's drag image over our windows

// -- format names --

static const struct {
	CLIPFORMAT cf;
	const char *name;
} standardFormats[] = {
	{CF_UNICODETEXT, "CF_UNICODETEXT"}, {CF_TEXT, "CF_TEXT"}, {CF_HDROP, "CF_HDROP"},
	{CF_DIB, "CF_DIB"},                 {CF_DIBV5, "CF_DIBV5"},
};

// formatName returns a malloc'd UTF-8 name for the format, or NULL.
static char *formatName(CLIPFORMAT cf) {
	for (size_t i = 0; i < sizeof(standardFormats) / sizeof(standardFormats[0]); i++) {
		if (standardFormats[i].cf == cf) {
			return _strdup(standardFormats[i].name);
		}
	}
	WCHAR wide[256];
	int n = GetClipboardFormatNameW(cf, wide, 256);
	if (n <= 0) {
		return NULL; // another predefined format
	}
	int size = WideCharToMultiByte(CP_UTF8, 0, wide, n, NULL, 0, NULL, NULL);
	char *name = malloc(size + 1);
	if (!name) {
		return NULL;
	}
	WideCharToMultiByte(CP_UTF8, 0, wide, n, name, size, NULL, NULL);
	name[size] = 0;
	return name;
}

static CLIPFORMAT formatID(const char *name) {
	for (size_t i = 0; i < sizeof(standardFormats) / sizeof(standardFormats[0]); i++) {
		if (strcmp(standardFormats[i].name, name) == 0) {
			return standardFormats[i].cf;
		}
	}
	WCHAR wide[256];
	if (MultiByteToWideChar(CP_UTF8, 0, name, -1, wide, 256) == 0) {
		return 0;
	}
	return (CLIPFORMAT)RegisterClipboardFormatW(wide);
}

static DWORD keyModifiers(DWORD keyState) {
	return keyState & (MK_SHIFT | MK_CONTROL | MK_ALT);
}

// -- drop target --

typedef struct {
	IDropTarget iface;
	LONG refs;
	HWND hwnd;
	IDataObject *data; // the drag over the window, held from DragEnter to DragLeave or Drop
} FyDropTarget;

typedef struct TargetNode {
	FyDropTarget *target;
	struct TargetNode *next;
} TargetNode;

static TargetNode *targetList;

static FyDropTarget *targetFor(HWND hwnd) {
	for (TargetNode *n = targetList; n; n = n->next) {
		if (n->target->hwnd == hwnd) {
			return n->target;
		}
	}
	return NULL;
}

static HRESULT STDMETHODCALLTYPE targetQueryInterface(IDropTarget *This, REFIID riid, void **ppv) {
	if (IsEqualIID(riid, &IID_IUnknown) || IsEqualIID(riid, &IID_IDropTarget)) {
		*ppv = This;
		IDropTarget_AddRef(This);
		return S_OK;
	}
	*ppv = NULL;
	return E_NOINTERFACE;
}

static ULONG STDMETHODCALLTYPE targetAddRef(IDropTarget *This) {
	return InterlockedIncrement(&((FyDropTarget *)This)->refs);
}

static ULONG STDMETHODCALLTYPE targetRelease(IDropTarget *This) {
	FyDropTarget *t = (FyDropTarget *)This;
	LONG refs = InterlockedDecrement(&t->refs);
	if (refs == 0) {
		if (t->data) {
			IDataObject_Release(t->data);
		}
		free(t);
	}
	return refs;
}

static void clientPoint(HWND hwnd, POINTL pt, LONG *x, LONG *y) {
	POINT p = {pt.x, pt.y};
	ScreenToClient(hwnd, &p);
	*x = p.x;
	*y = p.y;
}

static void dropData(FyDropTarget *t) {
	if (t->data) {
		IDataObject_Release(t->data);
		t->data = NULL;
	}
}

static HRESULT STDMETHODCALLTYPE targetDragEnter(IDropTarget *This, IDataObject *data, DWORD keyState, POINTL pt,
                                                 DWORD *effect) {
	FyDropTarget *t = (FyDropTarget *)This;
	dropData(t);
	t->data = data;
	IDataObject_AddRef(data);

	// list the offered formats
	char *names[128];
	int count = 0;
	IEnumFORMATETC *formats = NULL;
	if (SUCCEEDED(IDataObject_EnumFormatEtc(data, DATADIR_GET, &formats)) && formats) {
		FORMATETC fe;
		while (count < 128 && IEnumFORMATETC_Next(formats, 1, &fe, NULL) == S_OK) {
			if (fe.ptd) {
				CoTaskMemFree(fe.ptd);
			}
			if (!(fe.tymed & TYMED_HGLOBAL)) {
				continue;
			}
			char *name = formatName(fe.cfFormat);
			if (name) {
				names[count++] = name;
			}
		}
		IEnumFORMATETC_Release(formats);
	}

	LONG x, y;
	clientPoint(t->hwnd, pt, &x, &y);
	DWORD allowed = *effect;
	*effect = fyneWinEnter((uintptr_t)t->hwnd, names, count, allowed, keyModifiers(keyState), x, y);
	for (int i = 0; i < count; i++) {
		free(names[i]);
	}

	if (targetHelper) {
		POINT p = {pt.x, pt.y};
		IDropTargetHelper_DragEnter(targetHelper, t->hwnd, data, &p, *effect);
	}
	return S_OK;
}

static HRESULT STDMETHODCALLTYPE targetDragOver(IDropTarget *This, DWORD keyState, POINTL pt, DWORD *effect) {
	FyDropTarget *t = (FyDropTarget *)This;
	LONG x, y;
	clientPoint(t->hwnd, pt, &x, &y);
	*effect = fyneWinOver((uintptr_t)t->hwnd, *effect, keyModifiers(keyState), x, y);
	if (targetHelper) {
		POINT p = {pt.x, pt.y};
		IDropTargetHelper_DragOver(targetHelper, &p, *effect);
	}
	return S_OK;
}

static HRESULT STDMETHODCALLTYPE targetDragLeave(IDropTarget *This) {
	FyDropTarget *t = (FyDropTarget *)This;
	fyneWinLeave((uintptr_t)t->hwnd);
	if (targetHelper) {
		IDropTargetHelper_DragLeave(targetHelper);
	}
	dropData(t);
	return S_OK;
}

static HRESULT STDMETHODCALLTYPE targetDrop(IDropTarget *This, IDataObject *data, DWORD keyState, POINTL pt,
                                            DWORD *effect) {
	FyDropTarget *t = (FyDropTarget *)This;
	if (data != t->data) { // should not happen, but use what we were given
		dropData(t);
		t->data = data;
		IDataObject_AddRef(data);
	}
	LONG x, y;
	clientPoint(t->hwnd, pt, &x, &y);
	*effect = fyneWinDrop((uintptr_t)t->hwnd, *effect, keyModifiers(keyState), x, y);
	if (targetHelper) {
		POINT p = {pt.x, pt.y};
		IDropTargetHelper_Drop(targetHelper, data, &p, *effect);
	}
	dropData(t);
	return S_OK;
}

static IDropTargetVtbl targetVtbl = {
	targetQueryInterface, targetAddRef, targetRelease, targetDragEnter, targetDragOver, targetDragLeave, targetDrop,
};

unsigned char *fyneWinFetch(uintptr_t hwnd, const char *format, size_t *len) {
	*len = 0;
	FyDropTarget *t = targetFor((HWND)hwnd);
	if (!t || !t->data) {
		return NULL;
	}

	FORMATETC fe = {formatID(format), NULL, DVASPECT_CONTENT, -1, TYMED_HGLOBAL};
	STGMEDIUM medium;
	if (!fe.cfFormat || FAILED(IDataObject_GetData(t->data, &fe, &medium))) {
		return NULL;
	}
	unsigned char *copy = NULL;
	if (medium.tymed == TYMED_HGLOBAL && medium.hGlobal) {
		SIZE_T size = GlobalSize(medium.hGlobal);
		void *mem = GlobalLock(medium.hGlobal);
		if (mem && size > 0) {
			copy = malloc(size);
			if (copy) {
				memcpy(copy, mem, size);
				*len = size;
			}
		}
		if (mem) {
			GlobalUnlock(medium.hGlobal);
		}
	}
	ReleaseStgMedium(&medium);
	return copy;
}

int fyneWinInit(void) {
	if (oleReady) {
		return 0;
	}
	HRESULT hr = OleInitialize(NULL);
	if (FAILED(hr)) {
		return -1; // COM is set up in another mode on this thread
	}
	oleReady = 1;
	if (FAILED(CoCreateInstance(&CLSID_DragDropHelper, NULL, CLSCTX_INPROC_SERVER, &IID_IDropTargetHelper,
	                            (void **)&targetHelper))) {
		targetHelper = NULL;
	}
	return 0;
}

void fyneWinShutdown(void) {
	if (!oleReady) {
		return;
	}
	while (targetList) {
		fyneWinDetach((uintptr_t)targetList->target->hwnd);
	}
	if (targetHelper) {
		IDropTargetHelper_Release(targetHelper);
		targetHelper = NULL;
	}
	OleUninitialize();
	oleReady = 0;
}

int fyneWinAttach(uintptr_t hwnd) {
	if (!oleReady) {
		return -1;
	}
	FyDropTarget *t = calloc(1, sizeof(FyDropTarget));
	TargetNode *node = calloc(1, sizeof(TargetNode));
	if (!t || !node) {
		free(t);
		free(node);
		return -1;
	}
	t->iface.lpVtbl = &targetVtbl;
	t->refs = 1;
	t->hwnd = (HWND)hwnd;
	if (FAILED(RegisterDragDrop(t->hwnd, &t->iface))) {
		free(t);
		free(node);
		return -1;
	}
	node->target = t;
	node->next = targetList;
	targetList = node;
	return 0;
}

void fyneWinDetach(uintptr_t hwnd) {
	for (TargetNode **p = &targetList; *p; p = &(*p)->next) {
		if ((*p)->target->hwnd == (HWND)hwnd) {
			TargetNode *node = *p;
			*p = node->next;
			RevokeDragDrop(node->target->hwnd); // releases OLE's reference
			IDropTarget_Release(&node->target->iface);
			free(node);
			return;
		}
	}
}

// -- drag source: data object --

typedef struct {
	FORMATETC format;
	HGLOBAL data; // owned, copied for each GetData
} FyFormat;

typedef struct {
	IDataObject iface;
	LONG refs;
	int count, cap;
	FyFormat *formats;
} FyDataObject;

static HGLOBAL copyGlobal(const void *src, SIZE_T size) {
	HGLOBAL mem = GlobalAlloc(GMEM_MOVEABLE, size ? size : 1);
	if (!mem) {
		return NULL;
	}
	void *dst = GlobalLock(mem);
	if (!dst) {
		GlobalFree(mem);
		return NULL;
	}
	if (size) {
		memcpy(dst, src, size);
	}
	GlobalUnlock(mem);
	return mem;
}

static HGLOBAL duplicateGlobal(HGLOBAL src) {
	SIZE_T size = GlobalSize(src);
	void *mem = GlobalLock(src);
	if (!mem) {
		return NULL;
	}
	HGLOBAL copy = copyGlobal(mem, size);
	GlobalUnlock(src);
	return copy;
}

static int findFormat(FyDataObject *d, const FORMATETC *fe) {
	for (int i = 0; i < d->count; i++) {
		if (d->formats[i].format.cfFormat == fe->cfFormat && (fe->tymed & TYMED_HGLOBAL) &&
		    d->formats[i].format.dwAspect == fe->dwAspect) {
			return i;
		}
	}
	return -1;
}

static int addFormat(FyDataObject *d, CLIPFORMAT cf, HGLOBAL data) {
	if (d->count == d->cap) {
		int cap = d->cap ? d->cap * 2 : 8;
		FyFormat *bigger = realloc(d->formats, cap * sizeof(FyFormat));
		if (!bigger) {
			return -1;
		}
		d->formats = bigger;
		d->cap = cap;
	}
	FORMATETC fe = {cf, NULL, DVASPECT_CONTENT, -1, TYMED_HGLOBAL};
	d->formats[d->count].format = fe;
	d->formats[d->count].data = data;
	d->count++;
	return 0;
}

static HRESULT STDMETHODCALLTYPE dataQueryInterface(IDataObject *This, REFIID riid, void **ppv) {
	if (IsEqualIID(riid, &IID_IUnknown) || IsEqualIID(riid, &IID_IDataObject)) {
		*ppv = This;
		IDataObject_AddRef(This);
		return S_OK;
	}
	*ppv = NULL;
	return E_NOINTERFACE;
}

static ULONG STDMETHODCALLTYPE dataAddRef(IDataObject *This) {
	return InterlockedIncrement(&((FyDataObject *)This)->refs);
}

static ULONG STDMETHODCALLTYPE dataRelease(IDataObject *This) {
	FyDataObject *d = (FyDataObject *)This;
	LONG refs = InterlockedDecrement(&d->refs);
	if (refs == 0) {
		for (int i = 0; i < d->count; i++) {
			GlobalFree(d->formats[i].data);
		}
		free(d->formats);
		free(d);
	}
	return refs;
}

static HRESULT STDMETHODCALLTYPE dataGetData(IDataObject *This, FORMATETC *fe, STGMEDIUM *medium) {
	FyDataObject *d = (FyDataObject *)This;
	int i = findFormat(d, fe);
	if (i < 0) {
		return DV_E_FORMATETC;
	}
	HGLOBAL copy = duplicateGlobal(d->formats[i].data);
	if (!copy) {
		return E_OUTOFMEMORY;
	}
	medium->tymed = TYMED_HGLOBAL;
	medium->hGlobal = copy;
	medium->pUnkForRelease = NULL; // the caller frees the copy
	return S_OK;
}

static HRESULT STDMETHODCALLTYPE dataGetDataHere(IDataObject *This, FORMATETC *fe, STGMEDIUM *medium) {
	return E_NOTIMPL;
}

static HRESULT STDMETHODCALLTYPE dataQueryGetData(IDataObject *This, FORMATETC *fe) {
	return findFormat((FyDataObject *)This, fe) >= 0 ? S_OK : DV_E_FORMATETC;
}

static HRESULT STDMETHODCALLTYPE dataGetCanonicalFormatEtc(IDataObject *This, FORMATETC *in, FORMATETC *out) {
	*out = *in;
	out->ptd = NULL;
	return DATA_S_SAMEFORMATETC;
}

// dataSetData stores formats set by others, such as the shell's drag image.
static HRESULT STDMETHODCALLTYPE dataSetData(IDataObject *This, FORMATETC *fe, STGMEDIUM *medium, BOOL release) {
	FyDataObject *d = (FyDataObject *)This;
	if (fe->tymed != TYMED_HGLOBAL || medium->tymed != TYMED_HGLOBAL || !medium->hGlobal) {
		return DV_E_TYMED;
	}
	HGLOBAL copy = duplicateGlobal(medium->hGlobal);
	if (!copy) {
		return E_OUTOFMEMORY;
	}
	int i = findFormat(d, fe);
	if (i >= 0) {
		GlobalFree(d->formats[i].data);
		d->formats[i].data = copy;
	} else if (addFormat(d, fe->cfFormat, copy) != 0) {
		GlobalFree(copy);
		return E_OUTOFMEMORY;
	}
	if (release) {
		ReleaseStgMedium(medium);
	}
	return S_OK;
}

static HRESULT STDMETHODCALLTYPE dataEnumFormatEtc(IDataObject *This, DWORD direction, IEnumFORMATETC **e) {
	FyDataObject *d = (FyDataObject *)This;
	if (direction != DATADIR_GET) {
		*e = NULL;
		return E_NOTIMPL;
	}
	FORMATETC *list = malloc((d->count ? d->count : 1) * sizeof(FORMATETC));
	if (!list) {
		return E_OUTOFMEMORY;
	}
	for (int i = 0; i < d->count; i++) {
		list[i] = d->formats[i].format;
	}
	HRESULT hr = SHCreateStdEnumFmtEtc(d->count, list, e);
	free(list);
	return hr;
}

static HRESULT STDMETHODCALLTYPE dataDAdvise(IDataObject *This, FORMATETC *fe, DWORD flags, IAdviseSink *sink,
                                             DWORD *connection) {
	return OLE_E_ADVISENOTSUPPORTED;
}

static HRESULT STDMETHODCALLTYPE dataDUnadvise(IDataObject *This, DWORD connection) {
	return OLE_E_ADVISENOTSUPPORTED;
}

static HRESULT STDMETHODCALLTYPE dataEnumDAdvise(IDataObject *This, IEnumSTATDATA **e) {
	return OLE_E_ADVISENOTSUPPORTED;
}

static IDataObjectVtbl dataVtbl = {
	dataQueryInterface, dataAddRef,       dataRelease,   dataGetData,
	dataGetDataHere,    dataQueryGetData, dataGetCanonicalFormatEtc,
	dataSetData,        dataEnumFormatEtc, dataDAdvise,  dataDUnadvise,
	dataEnumDAdvise,
};

// -- drag source: drop source --

typedef struct {
	IDropSource iface;
	LONG refs;
} FyDropSource;

static HRESULT STDMETHODCALLTYPE sourceQueryInterface(IDropSource *This, REFIID riid, void **ppv) {
	if (IsEqualIID(riid, &IID_IUnknown) || IsEqualIID(riid, &IID_IDropSource)) {
		*ppv = This;
		IDropSource_AddRef(This);
		return S_OK;
	}
	*ppv = NULL;
	return E_NOINTERFACE;
}

static ULONG STDMETHODCALLTYPE sourceAddRef(IDropSource *This) {
	return InterlockedIncrement(&((FyDropSource *)This)->refs);
}

static ULONG STDMETHODCALLTYPE sourceRelease(IDropSource *This) {
	FyDropSource *s = (FyDropSource *)This;
	LONG refs = InterlockedDecrement(&s->refs);
	if (refs == 0) {
		free(s);
	}
	return refs;
}

static HRESULT STDMETHODCALLTYPE sourceQueryContinueDrag(IDropSource *This, BOOL escape, DWORD keyState) {
	if (escape) {
		return DRAGDROP_S_CANCEL;
	}
	if (!(keyState & MK_LBUTTON)) {
		return DRAGDROP_S_DROP;
	}
	return S_OK;
}

static HRESULT STDMETHODCALLTYPE sourceGiveFeedback(IDropSource *This, DWORD effect) {
	return DRAGDROP_S_USEDEFAULTCURSORS;
}

static IDropSourceVtbl sourceVtbl = {
	sourceQueryInterface, sourceAddRef, sourceRelease, sourceQueryContinueDrag, sourceGiveFeedback,
};

static HBITMAP createBitmap(unsigned char *bgra, int w, int h) {
	BITMAPINFO bi;
	memset(&bi, 0, sizeof(bi));
	bi.bmiHeader.biSize = sizeof(BITMAPINFOHEADER);
	bi.bmiHeader.biWidth = w;
	bi.bmiHeader.biHeight = -h; // top-down
	bi.bmiHeader.biPlanes = 1;
	bi.bmiHeader.biBitCount = 32;
	bi.bmiHeader.biCompression = BI_RGB;
	void *bits = NULL;
	HBITMAP bmp = CreateDIBSection(NULL, &bi, DIB_RGB_COLORS, &bits, NULL, 0);
	if (bmp && bits) {
		memcpy(bits, bgra, (size_t)w * h * 4);
	}
	return bmp;
}

unsigned long fyneWinDoDragDrop(int count, char **formats, unsigned char **data, size_t *lens,
                                unsigned long allowed, unsigned char *bgra, int w, int h, int hotX, int hotY) {
	if (!oleReady) {
		return DROPEFFECT_NONE;
	}
	FyDataObject *d = calloc(1, sizeof(FyDataObject));
	FyDropSource *s = calloc(1, sizeof(FyDropSource));
	if (!d || !s) {
		free(d);
		free(s);
		return DROPEFFECT_NONE;
	}
	d->iface.lpVtbl = &dataVtbl;
	d->refs = 1;
	s->iface.lpVtbl = &sourceVtbl;
	s->refs = 1;
	for (int i = 0; i < count; i++) {
		CLIPFORMAT cf = formatID(formats[i]);
		HGLOBAL mem = cf ? copyGlobal(data[i], lens[i]) : NULL;
		if (mem && addFormat(d, cf, mem) != 0) {
			GlobalFree(mem);
		}
	}

	IDragSourceHelper *helper = NULL;
	if (bgra && w > 0 && h > 0 &&
	    SUCCEEDED(CoCreateInstance(&CLSID_DragDropHelper, NULL, CLSCTX_INPROC_SERVER, &IID_IDragSourceHelper,
	                               (void **)&helper))) {
		SHDRAGIMAGE image;
		memset(&image, 0, sizeof(image));
		image.sizeDragImage.cx = w;
		image.sizeDragImage.cy = h;
		image.ptOffset.x = hotX;
		image.ptOffset.y = hotY;
		image.hbmpDragImage = createBitmap(bgra, w, h);
		image.crColorKey = CLR_NONE;
		if (!image.hbmpDragImage ||
		    FAILED(IDragSourceHelper_InitializeFromBitmap(helper, &image, &d->iface))) {
			if (image.hbmpDragImage) {
				DeleteObject(image.hbmpDragImage); // the helper owns it only on success
			}
		}
	}

	DWORD effect = DROPEFFECT_NONE;
	HRESULT hr = DoDragDrop(&d->iface, &s->iface, allowed, &effect);
	if (hr != DRAGDROP_S_DROP) {
		effect = DROPEFFECT_NONE;
	}

	if (helper) {
		IDragSourceHelper_Release(helper);
	}
	IDropSource_Release(&s->iface);
	IDataObject_Release(&d->iface);
	return effect;
}
