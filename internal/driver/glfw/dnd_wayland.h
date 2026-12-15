#ifndef FYNE_DND_WAYLAND_H
#define FYNE_DND_WAYLAND_H

#include <stddef.h>
#include <stdint.h>

// Wayland drag and drop, using the core wl_data_device protocol.
//
// Drop target events are dispatched on GLFW's default queue, so they reach Go
// on the main thread while GLFW polls for events. An outgoing drag's data
// source uses a private queue served by its own thread: GLFW's data device
// may read our own drag synchronously on the main thread when it is dropped
// onto one of our windows, which would otherwise deadlock.

// fyneWlInit binds the globals needed on the given wl_display. It returns 0
// on success, 1 if GLFW's data device could not be kept out of drags and -1
// if drag and drop is not available.
int fyneWlInit(void *display);

// fyneWlShutdown releases everything created by fyneWlInit.
void fyneWlShutdown(void);

// fyneWlReceive reads the content of the current drag offer for the given
// type. It returns a malloc'd buffer (free it) or NULL.
unsigned char *fyneWlReceive(const char *mime, size_t *len);

// fyneWlStartDrag starts a drag from the given surface with the given
// content, ARGB8888 icon pixels (may be NULL) and Wayland action mask.
// It returns 0 when the compositor was asked to start the drag.
int fyneWlStartDrag(void *surface, int count, char **mimes, unsigned char **data, size_t *lens,
                    uint32_t actions, unsigned char *icon, int iconW, int iconH);

// fyneWlFinishDrag releases the resources of the outgoing drag. Called before
// the drag ended it cancels the drag, without reporting it.
void fyneWlFinishDrag(void);

#endif
