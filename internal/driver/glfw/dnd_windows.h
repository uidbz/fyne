#ifndef FYNE_DND_WINDOWS_H
#define FYNE_DND_WINDOWS_H

#include <stddef.h>
#include <stdint.h>

// OLE drag and drop. Everything runs on the main thread, which owns the
// windows: OLE calls our IDropTarget while messages are dispatched, both in
// GLFW's event polling and in the modal loop of DoDragDrop.

// fyneWinInit initialises OLE on the calling thread, returning 0 on success.
int fyneWinInit(void);
void fyneWinShutdown(void);

// fyneWinAttach registers a window as a drop target, returning 0 on success.
int fyneWinAttach(uintptr_t hwnd);
void fyneWinDetach(uintptr_t hwnd);

// fyneWinFetch reads the given format of the drag over hwnd. It returns a
// malloc'd buffer (free it) or NULL.
unsigned char *fyneWinFetch(uintptr_t hwnd, const char *format, size_t *len);

// fyneWinDoDragDrop runs a drag with the given formats and optional top-down,
// premultiplied BGRA preview. It returns the DROPEFFECT performed.
unsigned long fyneWinDoDragDrop(int count, char **formats, unsigned char **data, size_t *lens,
                                unsigned long allowed, unsigned char *bgra, int w, int h, int hotX, int hotY);

#endif
