#ifndef FYNE_DND_X11_H
#define FYNE_DND_X11_H

#include <stddef.h>
#include <stdint.h>

// X11 drag and drop (XDND version 5), on a private X connection served by its
// own thread. Each Fyne window gets an unmapped proxy window (XdndProxy), so
// XDND messages reach this connection rather than GLFW's.

// fyneX11Init opens the connection and starts its thread. It returns 0 on success.
int fyneX11Init(void);

// fyneX11Shutdown stops the thread and closes the connection.
void fyneX11Shutdown(void);

// fyneX11Attach makes the given GLFW window a drop target, returning 0 on success.
int fyneX11Attach(unsigned long window);

// fyneX11Detach removes the drop target of a window.
void fyneX11Detach(unsigned long window);

// -- drags into our windows, called on the main thread --

// fyneX11ToWindow translates root coordinates into window coordinates.
void fyneX11ToWindow(unsigned long window, int rootX, int rootY, int *x, int *y);

// fyneX11Status answers the last XdndPosition for window with the given
// action atom, or 0 to reject.
void fyneX11Status(unsigned long window, unsigned long action);

// fyneX11Fetch converts the drag data for the window to the given target
// atom name. It returns a malloc'd buffer (free it) or NULL.
unsigned char *fyneX11Fetch(unsigned long window, const char *target, size_t *len);

// fyneX11Finished tells the source that the drop on window completed.
void fyneX11Finished(unsigned long window, int accepted, unsigned long action);

// -- drags from our windows, called on the main thread --

// fyneX11SourceBegin takes the XdndSelection with the given content.
int fyneX11SourceBegin(int count, char **targets, unsigned char **data, size_t *lens);

// fyneX11SourceTarget finds the XDND aware window at the root position. It
// returns that window, or 0, and sets *version and *proxy.
unsigned long fyneX11SourceTarget(int rootX, int rootY, int *version, unsigned long *proxy);

// fyneX11ToRoot translates window coordinates into root coordinates.
void fyneX11ToRoot(unsigned long window, int x, int y, int *rootX, int *rootY);

// fyneX11SourceMove reports the drag position to target (0 for none),
// sending XdndEnter and XdndLeave as the target changes.
void fyneX11SourceMove(unsigned long target, unsigned long proxy, int version, int rootX, int rootY,
                       unsigned long action);

// fyneX11SourceDrop drops on the current target. It returns 0 when a drop
// was sent, then fyneX11GoSourceFinished reports the result.
int fyneX11SourceDrop(void);

// fyneX11SourceEnd leaves any target and releases the source data.
void fyneX11SourceEnd(void);

// fyneX11SourceAction returns the action atom the current target accepted, or 0.
unsigned long fyneX11SourceAction(void);

// fyneX11Atom returns the atom for a name, fyneX11AtomName the reverse (free it).
unsigned long fyneX11Atom(const char *name);
char *fyneX11AtomName(unsigned long atom);

#endif
