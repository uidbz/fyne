//go:build (linux || freebsd || openbsd || netbsd) && !wasm && !test_web_driver && !no_native_dnd && (wayland || !x11)

#define _GNU_SOURCE
#include "dnd_wayland.h"

#include <errno.h>
#include <fcntl.h>
#include <poll.h>
#include <pthread.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <time.h>
#include <unistd.h>
#include <wayland-client.h>

#include "_cgo_export.h"

#define WL_ACTION_NONE 0
#define FETCH_TIMEOUT_MS 2000
#define SEND_TIMEOUT_MS 5000
#define MAX_TRANSFER (64 * 1024 * 1024)

typedef struct FyWlOffer {
	struct wl_data_offer *offer;
	char **types;
	int ntypes, cap;
	uint32_t sourceActions, action;
	struct FyWlOffer *next;
} FyWlOffer;

static struct {
	struct wl_display *dpy;
	struct wl_registry *registry;
	struct wl_seat *seat;
	struct wl_data_device_manager *manager;
	uint32_t managerVersion;
	struct wl_data_device *device;
	struct wl_pointer *pointer;
	struct wl_compositor *compositor;
	struct wl_shm *shm;

	FyWlOffer *offers; // announced offers that have not been entered yet
	FyWlOffer *drag;   // the drag over one of our surfaces
	struct wl_surface *dragSurface;
	uint32_t enterSerial;
	uint32_t response; // the single action we last asked the compositor for

	struct wl_surface *pointerFocus, *pressSurface;
	uint32_t pressSerial;
	int pressed;

	int shared; // GLFW uses our data device, see shareGlfwDevice

	// GLFW's own data device, kept alive but silenced, and its offers
	struct wl_data_device *glfwDevice;
	struct wl_data_offer *glfwSelection, *glfwDrag;
	int glfwDropped;
} g;

// GLFW's listeners, which receive the clipboard events of our data device.
static const struct wl_data_device_listener *glfwListener;
static const struct wl_data_offer_listener *glfwOfferListener;

// -- offers --

static void freeOffer(FyWlOffer *o) {
	if (!o) {
		return;
	}
	if (o->offer) {
		wl_data_offer_destroy(o->offer);
	}
	for (int i = 0; i < o->ntypes; i++) {
		free(o->types[i]);
	}
	free(o->types);
	free(o);
}

static FyWlOffer *takeOffer(struct wl_data_offer *offer) {
	for (FyWlOffer **p = &g.offers; *p; p = &(*p)->next) {
		if ((*p)->offer == offer) {
			FyWlOffer *o = *p;
			*p = o->next;
			o->next = NULL;
			return o;
		}
	}
	return NULL;
}

static void offerOffer(void *data, struct wl_data_offer *offer, const char *mime) {
	FyWlOffer *o = data;
	if (g.shared && glfwOfferListener) {
		glfwOfferListener->offer(NULL, offer, mime);
	}
	if (o->ntypes == o->cap) {
		int cap = o->cap ? o->cap * 2 : 8;
		char **types = realloc(o->types, cap * sizeof(char *));
		if (!types) {
			return;
		}
		o->types = types;
		o->cap = cap;
	}
	o->types[o->ntypes] = strdup(mime);
	if (o->types[o->ntypes]) {
		o->ntypes++;
	}
}

static void offerSourceActions(void *data, struct wl_data_offer *offer, uint32_t actions) {
	FyWlOffer *o = data;
	o->sourceActions = actions;
	if (o == g.drag && g.dragSurface) {
		fyneWlActionsChanged((uintptr_t)g.dragSurface, actions);
	}
}

static void offerAction(void *data, struct wl_data_offer *offer, uint32_t action) {
	((FyWlOffer *)data)->action = action;
}

static const struct wl_data_offer_listener offerListener = {
	offerOffer,
	offerSourceActions,
	offerAction,
};

// -- drop target --

static void respond(uint32_t action) {
	FyWlOffer *o = g.drag;
	if (!o) {
		return;
	}
	g.response = action;
	const char *mime = (action != WL_ACTION_NONE && o->ntypes > 0) ? o->types[0] : NULL;
	wl_data_offer_accept(o->offer, g.enterSerial, mime);
	if (g.managerVersion >= 3) {
		wl_data_offer_set_actions(o->offer, action, action);
	}
}

static void deviceDataOffer(void *data, struct wl_data_device *device, struct wl_data_offer *offer) {
	FyWlOffer *o = calloc(1, sizeof(FyWlOffer));
	if (!o) {
		wl_data_offer_destroy(offer);
		return;
	}
	o->offer = offer;
	o->sourceActions = WL_DATA_DEVICE_MANAGER_DND_ACTION_COPY; // version 1 sources only copy
	o->next = g.offers;
	g.offers = o;

	if (g.shared) {
		// GLFW tracks the offer for its clipboard and adds its listener, which
		// only knows the "offer" event. Ours replaces it and forwards that.
		glfwListener->data_offer(NULL, device, offer);
		void **object = (void **)offer; // a wl_proxy starts with its interface and listener
		if (object[1]) {
			if (!glfwOfferListener) {
				glfwOfferListener = object[1];
			}
			object[1] = (void *)&offerListener;
			wl_proxy_set_user_data((struct wl_proxy *)offer, o);
			return;
		}
	}
	wl_data_offer_add_listener(offer, &offerListener, o);
}

static void endDrag(void) {
	freeOffer(g.drag);
	g.drag = NULL;
	g.dragSurface = NULL;
}

static void deviceEnter(void *data, struct wl_data_device *device, uint32_t serial, struct wl_surface *surface,
                        wl_fixed_t x, wl_fixed_t y, struct wl_data_offer *offer) {
	endDrag();
	if (!offer) {
		return;
	}
	g.drag = takeOffer(offer);
	if (!g.drag) {
		return;
	}
	g.enterSerial = serial;
	g.dragSurface = surface;

	uint32_t action = fyneWlEnter((uintptr_t)surface, wl_fixed_to_double(x), wl_fixed_to_double(y),
	                              g.drag->types, g.drag->ntypes, g.drag->sourceActions);
	respond(action);
}

static void deviceLeave(void *data, struct wl_data_device *device) {
	if (g.dragSurface) {
		fyneWlLeave((uintptr_t)g.dragSurface);
	}
	endDrag();
}

static void deviceMotion(void *data, struct wl_data_device *device, uint32_t time, wl_fixed_t x, wl_fixed_t y) {
	if (!g.drag || !g.dragSurface) {
		return;
	}
	uint32_t action = fyneWlMotion((uintptr_t)g.dragSurface, wl_fixed_to_double(x), wl_fixed_to_double(y));
	respond(action); // every time, so ours is the last accept the compositor sees
}

static void deviceDrop(void *data, struct wl_data_device *device) {
	FyWlOffer *o = g.drag;
	if (!o || !g.dragSurface) {
		return;
	}
	// The compositor reports its choice through the offer's action event, but
	// a choice made through another offer of the same drag (such as GLFW's)
	// is not reported here. As we only ask for one action, it is that one.
	uint32_t action = WL_DATA_DEVICE_MANAGER_DND_ACTION_COPY;
	if (g.managerVersion >= 3) {
		action = o->action != WL_ACTION_NONE ? o->action : g.response;
	}
	int handled = fyneWlDrop((uintptr_t)g.dragSurface, action);
	if (handled && g.managerVersion >= 3 && action != WL_ACTION_NONE) {
		wl_data_offer_finish(o->offer);
	}
	endDrag();
}

static void deviceSelection(void *data, struct wl_data_device *device, struct wl_data_offer *offer) {
	FyWlOffer *o = offer ? takeOffer(offer) : NULL;
	if (!g.shared) {
		freeOffer(o); // GLFW's own device handles the clipboard
		return;
	}
	if (o) {
		o->offer = NULL; // owned by GLFW from now on
		freeOffer(o);
	}
	glfwListener->selection(NULL, device, offer);
}

static const struct wl_data_device_listener deviceListener = {
	deviceDataOffer, deviceEnter, deviceLeave, deviceMotion, deviceDrop, deviceSelection,
};

// -- sharing our data device with GLFW --
//
// GLFW creates its own wl_data_device, for the clipboard and file drops, but a
// client should have one per seat: mutter only sends events to the newest,
// while wlroots sends drags to both and takes GLFW destroying its offer on
// entering a drag without a file list as the end of the drop. So GLFW is
// switched to our data device: it keeps receiving the clipboard events, and
// drags are left to us.

// GLFW's library state. Its Wayland part (_GLFWlibraryWayland in GLFW's
// wl_platform.h) starts with the wl_display, and the wl_data_device is the
// tenth pointer.
extern char _glfw[];
#define GLFW_DATA_DEVICE_SLOT 9
#define GLFW_STATE_SEARCH (1024 * 1024)

// readable reports whether size bytes at p can be read, without faulting.
static int readable(const void *p, size_t size) {
	int fds[2];
	if (!p || pipe(fds) != 0) {
		return 0;
	}
	ssize_t n = write(fds[1], p, size);
	close(fds[0]);
	close(fds[1]);
	return n == (ssize_t)size;
}

// isDataDevice checks that p is a wl_proxy (whose first member is a wl_object
// holding the interface and listener) for a wl_data_device with a listener.
static int isDataDevice(void *p) {
	if (((uintptr_t)p % sizeof(void *)) != 0 || !readable(p, 2 * sizeof(void *))) {
		return 0;
	}
	void **object = p;
	const struct wl_interface *iface = object[0];
	if (!readable(iface, sizeof(char *)) || !readable(iface->name, sizeof("wl_data_device"))) {
		return 0;
	}
	return strcmp(iface->name, "wl_data_device") == 0 && object[1] != NULL;
}

// GLFW's data device stays alive: destroying it would not stop the compositor
// from sending it new offers, whose ids libwayland then fails to track. It is
// given this listener instead, which keeps every offer for as long as the
// compositor relies on it.

static void silentOfferOffer(void *data, struct wl_data_offer *offer, const char *mime) {}
static void silentOfferSourceActions(void *data, struct wl_data_offer *offer, uint32_t actions) {}
static void silentOfferAction(void *data, struct wl_data_offer *offer, uint32_t action) {}

static const struct wl_data_offer_listener silentOfferListener = {
	silentOfferOffer, silentOfferSourceActions, silentOfferAction,
};

static void silentDataOffer(void *data, struct wl_data_device *device, struct wl_data_offer *offer) {
	wl_data_offer_add_listener(offer, &silentOfferListener, NULL);
}

static void silentEnter(void *data, struct wl_data_device *device, uint32_t serial, struct wl_surface *surface,
                        wl_fixed_t x, wl_fixed_t y, struct wl_data_offer *offer) {
	g.glfwDrag = offer; // not destroyed while the drag is over us: that would end it
	g.glfwDropped = 0;
}

static void silentLeave(void *data, struct wl_data_device *device) {
	// Once the pointer has left, the compositor no longer ties the offer to
	// the drag. An offer that was dropped stays tied to it, and is kept.
	if (g.glfwDrag && !g.glfwDropped) {
		wl_data_offer_destroy(g.glfwDrag);
	}
	g.glfwDrag = NULL;
}

static void silentMotion(void *data, struct wl_data_device *device, uint32_t time, wl_fixed_t x, wl_fixed_t y) {}

static void silentDrop(void *data, struct wl_data_device *device) {
	g.glfwDropped = 1;
}

static void silentSelection(void *data, struct wl_data_device *device, struct wl_data_offer *offer) {
	if (g.glfwSelection) {
		wl_data_offer_destroy(g.glfwSelection);
	}
	g.glfwSelection = offer;
}

static const struct wl_data_device_listener silentDeviceListener = {
	silentDataOffer, silentEnter, silentLeave, silentMotion, silentDrop, silentSelection,
};

// shareGlfwDevice finds GLFW's data device, makes GLFW use ours instead and
// silences its own.
static int shareGlfwDevice(void) {
	void **words = (void **)_glfw;
	size_t count = GLFW_STATE_SEARCH / sizeof(void *);
	for (size_t i = 0; i + GLFW_DATA_DEVICE_SLOT < count; i++) {
		if (((uintptr_t)&words[i] % 4096) == 0 && !readable(&words[i], sizeof(void *) * (GLFW_DATA_DEVICE_SLOT + 1))) {
			break; // the end of the mapped data
		}
		if (words[i] != (void *)g.dpy) {
			continue;
		}
		void *device = words[i + GLFW_DATA_DEVICE_SLOT];
		if (device == g.device || !isDataDevice(device)) {
			continue;
		}

		void **object = device;
		glfwListener = object[1];
		object[1] = (void *)&silentDeviceListener;
		words[i + GLFW_DATA_DEVICE_SLOT] = g.device;
		g.glfwDevice = device;
		g.shared = 1;
		return 0;
	}
	return -1;
}

// fyneWlReceive is called by Go during the drop, on the main thread.
unsigned char *fyneWlReceive(const char *mime, size_t *len) {
	*len = 0;
	if (!g.drag) {
		return NULL;
	}

	int fds[2];
	if (pipe(fds) != 0) {
		return NULL;
	}
	fcntl(fds[0], F_SETFD, FD_CLOEXEC);
	fcntl(fds[1], F_SETFD, FD_CLOEXEC);
	wl_data_offer_receive(g.drag->offer, mime, fds[1]);
	wl_display_flush(g.dpy);
	close(fds[1]); // the request holds its own copy, we see EOF when the source closes it

	size_t size = 0, cap = 4096;
	unsigned char *buf = malloc(cap);
	struct timespec start;
	clock_gettime(CLOCK_MONOTONIC, &start);
	while (buf) {
		struct timespec now;
		clock_gettime(CLOCK_MONOTONIC, &now);
		int elapsed = (now.tv_sec - start.tv_sec) * 1000 + (now.tv_nsec - start.tv_nsec) / 1000000;
		if (elapsed >= FETCH_TIMEOUT_MS) {
			free(buf);
			buf = NULL; // a partial transfer is no transfer
			break;
		}

		struct pollfd pfd = {fds[0], POLLIN, 0};
		int ready = poll(&pfd, 1, FETCH_TIMEOUT_MS - elapsed);
		if (ready < 0 && errno == EINTR) {
			continue;
		}
		if (ready <= 0) {
			continue; // re-check the timeout
		}

		if (size == cap) {
			if (cap >= MAX_TRANSFER) {
				free(buf);
				buf = NULL;
				break;
			}
			unsigned char *bigger = realloc(buf, cap * 2);
			if (!bigger) {
				free(buf);
				buf = NULL;
				break;
			}
			buf = bigger;
			cap *= 2;
		}
		ssize_t n = read(fds[0], buf + size, cap - size);
		if (n < 0 && errno == EINTR) {
			continue;
		}
		if (n <= 0) {
			if (n < 0) {
				free(buf);
				buf = NULL;
			}
			break; // EOF: complete
		}
		size += n;
	}
	close(fds[0]);
	if (buf) {
		*len = size;
	}
	return buf;
}

// -- pointer, for the serial of the press that starts a drag --

static void pointerEnter(void *data, struct wl_pointer *p, uint32_t serial, struct wl_surface *surface,
                         wl_fixed_t x, wl_fixed_t y) {
	g.pointerFocus = surface;
	if (surface) {
		// GLFW reports no position when the pointer enters, so a click before
		// the first motion would land where the pointer left, such as where
		// a drag started before the compositor took the pointer.
		fyneWlPointerEnter((uintptr_t)surface, wl_fixed_to_double(x), wl_fixed_to_double(y));
	}
}

static void pointerLeave(void *data, struct wl_pointer *p, uint32_t serial, struct wl_surface *surface) {
	g.pointerFocus = NULL;
	g.pressed = 0; // a grab, such as a drag, took the pointer
}

static void pointerMotion(void *data, struct wl_pointer *p, uint32_t time, wl_fixed_t x, wl_fixed_t y) {}

static void pointerButton(void *data, struct wl_pointer *p, uint32_t serial, uint32_t time, uint32_t button,
                          uint32_t state) {
	if (state == WL_POINTER_BUTTON_STATE_PRESSED) {
		g.pressSerial = serial;
		g.pressSurface = g.pointerFocus;
		g.pressed = 1;
	} else {
		g.pressed = 0;
	}
}

static void pointerAxis(void *data, struct wl_pointer *p, uint32_t time, uint32_t axis, wl_fixed_t value) {}
static void pointerFrame(void *data, struct wl_pointer *p) {}
static void pointerAxisSource(void *data, struct wl_pointer *p, uint32_t source) {}
static void pointerAxisStop(void *data, struct wl_pointer *p, uint32_t time, uint32_t axis) {}
static void pointerAxisDiscrete(void *data, struct wl_pointer *p, uint32_t axis, int32_t discrete) {}

static const struct wl_pointer_listener pointerListener = {
	.enter = pointerEnter,
	.leave = pointerLeave,
	.motion = pointerMotion,
	.button = pointerButton,
	.axis = pointerAxis,
	.frame = pointerFrame,
	.axis_source = pointerAxisSource,
	.axis_stop = pointerAxisStop,
	.axis_discrete = pointerAxisDiscrete,
};

static void seatCapabilities(void *data, struct wl_seat *seat, uint32_t caps) {
	if ((caps & WL_SEAT_CAPABILITY_POINTER) && !g.pointer) {
		g.pointer = wl_seat_get_pointer(seat);
		wl_pointer_add_listener(g.pointer, &pointerListener, NULL);
	} else if (!(caps & WL_SEAT_CAPABILITY_POINTER) && g.pointer) {
		wl_pointer_destroy(g.pointer);
		g.pointer = NULL;
	}
}

static void seatName(void *data, struct wl_seat *seat, const char *name) {}

static const struct wl_seat_listener seatListener = {seatCapabilities, seatName};

// -- globals --

static void registryGlobal(void *data, struct wl_registry *registry, uint32_t name, const char *iface,
                           uint32_t version) {
	if (strcmp(iface, wl_seat_interface.name) == 0 && !g.seat) {
		g.seat = wl_registry_bind(registry, name, &wl_seat_interface, version < 5 ? version : 5);
		wl_seat_add_listener(g.seat, &seatListener, NULL);
	} else if (strcmp(iface, wl_data_device_manager_interface.name) == 0 && !g.manager) {
		g.managerVersion = version < 3 ? version : 3;
		g.manager = wl_registry_bind(registry, name, &wl_data_device_manager_interface, g.managerVersion);
	} else if (strcmp(iface, wl_compositor_interface.name) == 0 && !g.compositor) {
		g.compositor = wl_registry_bind(registry, name, &wl_compositor_interface, version < 4 ? version : 4);
	} else if (strcmp(iface, wl_shm_interface.name) == 0 && !g.shm) {
		g.shm = wl_registry_bind(registry, name, &wl_shm_interface, 1);
	}
}

static void registryGlobalRemove(void *data, struct wl_registry *registry, uint32_t name) {}

static const struct wl_registry_listener registryListener = {registryGlobal, registryGlobalRemove};

int fyneWlInit(void *display) {
	if (g.dpy) {
		return 0;
	}
	memset(&g, 0, sizeof(g));
	g.dpy = display;

	// Bind on a private queue so that the roundtrips do not dispatch GLFW's
	// events from here, then move our objects to the default queue that GLFW
	// dispatches while it polls for events.
	struct wl_event_queue *queue = wl_display_create_queue(g.dpy);
	struct wl_display *wrapper = wl_proxy_create_wrapper(g.dpy);
	if (!queue || !wrapper) {
		g.dpy = NULL;
		return -1;
	}
	wl_proxy_set_queue((struct wl_proxy *)wrapper, queue);
	g.registry = wl_display_get_registry(wrapper);
	wl_proxy_wrapper_destroy(wrapper);
	wl_registry_add_listener(g.registry, &registryListener, NULL);

	wl_display_roundtrip_queue(g.dpy, queue); // globals
	wl_display_roundtrip_queue(g.dpy, queue); // seat capabilities

	if (g.seat) {
		wl_proxy_set_queue((struct wl_proxy *)g.seat, NULL);
	}
	if (g.pointer) {
		wl_proxy_set_queue((struct wl_proxy *)g.pointer, NULL);
	}
	if (g.manager) {
		wl_proxy_set_queue((struct wl_proxy *)g.manager, NULL);
	}
	if (g.compositor) {
		wl_proxy_set_queue((struct wl_proxy *)g.compositor, NULL);
	}
	if (g.shm) {
		wl_proxy_set_queue((struct wl_proxy *)g.shm, NULL);
	}
	wl_registry_destroy(g.registry);
	g.registry = NULL;
	wl_event_queue_destroy(queue);

	if (!g.seat || !g.manager) {
		fyneWlShutdown();
		return -1;
	}
	g.device = wl_data_device_manager_get_data_device(g.manager, g.seat);
	wl_data_device_add_listener(g.device, &deviceListener, NULL);
	wl_display_flush(g.dpy);
	if (shareGlfwDevice() != 0) {
		return 1; // working, but GLFW's data device may interfere
	}
	return 0;
}

// -- drag source --

static struct {
	struct wl_data_source *source;
	struct wl_event_queue *queue;
	pthread_t thread;
	int threadRunning;
	int wake[2];

	int count;
	char **mimes;
	unsigned char **data;
	size_t *lens;

	struct wl_surface *icon;
	struct wl_buffer *buffer;
	void *pixels;
	size_t pixelsSize;

	uint32_t action;
	int dropPerformed;
	int stop; // set by the main thread, read by the source thread
} s;

static void writeAll(int fd, const unsigned char *data, size_t len) {
	size_t done = 0;
	while (done < len) {
		struct pollfd pfd = {fd, POLLOUT, 0};
		int ready = poll(&pfd, 1, SEND_TIMEOUT_MS);
		if (ready < 0 && errno == EINTR) {
			continue;
		}
		if (ready <= 0) {
			return; // the receiver stopped reading
		}
		ssize_t n = write(fd, data + done, len - done);
		if (n < 0 && (errno == EINTR || errno == EAGAIN)) {
			continue;
		}
		if (n <= 0) {
			return;
		}
		done += n;
	}
}

static void sourceTarget(void *data, struct wl_data_source *src, const char *mime) {}

static void sourceSend(void *data, struct wl_data_source *src, const char *mime, int32_t fd) {
	for (int i = 0; i < s.count; i++) {
		if (strcmp(s.mimes[i], mime) == 0) {
			int flags = fcntl(fd, F_GETFL);
			fcntl(fd, F_SETFL, flags | O_NONBLOCK);
			writeAll(fd, s.data[i], s.lens[i]);
			break;
		}
	}
	close(fd);
}

static void sourceEnded(uint32_t action) {
	if (__atomic_exchange_n(&s.stop, 1, __ATOMIC_SEQ_CST)) {
		return; // already reported
	}
	fyneWlDragEnded(action);
}

static void sourceCancelled(void *data, struct wl_data_source *src) {
	sourceEnded(WL_ACTION_NONE);
}

static void sourceDropPerformed(void *data, struct wl_data_source *src) {
	s.dropPerformed = 1;
}

static void sourceFinished(void *data, struct wl_data_source *src) {
	sourceEnded(s.action);
}

static void sourceAction(void *data, struct wl_data_source *src, uint32_t action) {
	s.action = action;
}

static const struct wl_data_source_listener sourceListener = {
	sourceTarget, sourceSend, sourceCancelled, sourceDropPerformed, sourceFinished, sourceAction,
};

// sourceThread dispatches the data source's private queue, so that drag data
// is sent even while the main thread is blocked reading it.
static void *sourceThread(void *arg) {
	int fd = wl_display_get_fd(g.dpy);
	while (!__atomic_load_n(&s.stop, __ATOMIC_SEQ_CST)) {
		while (wl_display_prepare_read_queue(g.dpy, s.queue) != 0) {
			wl_display_dispatch_queue_pending(g.dpy, s.queue);
		}
		wl_display_flush(g.dpy);

		struct pollfd pfd[2] = {{fd, POLLIN, 0}, {s.wake[0], POLLIN, 0}};
		int ready = poll(pfd, 2, 1000);
		if (ready > 0 && (pfd[0].revents & POLLIN)) {
			wl_display_read_events(g.dpy);
		} else {
			wl_display_cancel_read(g.dpy);
		}
		if (ready > 0 && (pfd[1].revents & POLLIN)) {
			break;
		}
		wl_display_dispatch_queue_pending(g.dpy, s.queue);
	}
	return NULL;
}

static int createIcon(unsigned char *pixels, int w, int h) {
	if (!pixels || w <= 0 || h <= 0 || !g.compositor || !g.shm) {
		return 0;
	}
	size_t stride = (size_t)w * 4, size = stride * h;
#ifdef __linux__
	int fd = memfd_create("fyne-drag-icon", MFD_CLOEXEC);
#else
	char name[] = "/fyne-drag-icon-XXXXXX";
	int fd = -1;
	for (int i = 0; i < 8 && fd < 0; i++) {
		for (char *c = name + 16; *c; c++) {
			*c = 'a' + rand() % 26;
		}
		fd = shm_open(name, O_RDWR | O_CREAT | O_EXCL, 0600);
		if (fd >= 0) {
			shm_unlink(name);
		}
	}
#endif
	if (fd < 0) {
		return 0;
	}
	if (ftruncate(fd, size) != 0) {
		close(fd);
		return 0;
	}
	void *mem = mmap(NULL, size, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0);
	if (mem == MAP_FAILED) {
		close(fd);
		return 0;
	}
	memcpy(mem, pixels, size);

	struct wl_shm_pool *pool = wl_shm_create_pool(g.shm, fd, size);
	s.buffer = wl_shm_pool_create_buffer(pool, 0, w, h, stride, WL_SHM_FORMAT_ARGB8888);
	wl_shm_pool_destroy(pool);
	close(fd);
	s.pixels = mem;
	s.pixelsSize = size;

	s.icon = wl_compositor_create_surface(g.compositor);
	return 1;
}

int fyneWlStartDrag(void *surface, int count, char **mimes, unsigned char **data, size_t *lens,
                    uint32_t actions, unsigned char *icon, int iconW, int iconH) {
	if (!g.dpy || !g.device || !g.manager || s.source) {
		return -1;
	}
	if (!g.pressed || g.pressSurface != surface) {
		return -1; // no implicit grab on this surface to start the drag from
	}

	memset(&s, 0, sizeof(s));
	s.wake[0] = s.wake[1] = -1;
	s.count = count;
	s.mimes = calloc(count, sizeof(char *));
	s.data = calloc(count, sizeof(unsigned char *));
	s.lens = calloc(count, sizeof(size_t));
	if (!s.mimes || !s.data || !s.lens) {
		fyneWlFinishDrag();
		return -1;
	}
	for (int i = 0; i < count; i++) {
		s.mimes[i] = strdup(mimes[i]);
		s.data[i] = malloc(lens[i] ? lens[i] : 1);
		if (!s.mimes[i] || !s.data[i]) {
			fyneWlFinishDrag();
			return -1;
		}
		memcpy(s.data[i], data[i], lens[i]);
		s.lens[i] = lens[i];
	}

	if (pipe(s.wake) != 0) {
		s.wake[0] = s.wake[1] = -1;
		fyneWlFinishDrag();
		return -1;
	}
	s.queue = wl_display_create_queue(g.dpy);
	struct wl_data_device_manager *manager = wl_proxy_create_wrapper(g.manager);
	wl_proxy_set_queue((struct wl_proxy *)manager, s.queue);
	s.source = wl_data_device_manager_create_data_source(manager);
	wl_proxy_wrapper_destroy(manager);
	wl_data_source_add_listener(s.source, &sourceListener, NULL);
	for (int i = 0; i < count; i++) {
		wl_data_source_offer(s.source, s.mimes[i]);
	}
	if (g.managerVersion >= 3) {
		wl_data_source_set_actions(s.source, actions);
	}
	s.action = (actions & WL_DATA_DEVICE_MANAGER_DND_ACTION_COPY) ? WL_DATA_DEVICE_MANAGER_DND_ACTION_COPY : actions;

	createIcon(icon, iconW, iconH);
	wl_data_device_start_drag(g.device, s.source, surface, s.icon, g.pressSerial);
	if (s.icon) {
		wl_surface_attach(s.icon, s.buffer, 12, 12);
		wl_surface_damage(s.icon, 0, 0, iconW, iconH);
		wl_surface_commit(s.icon);
	}
	wl_display_flush(g.dpy);

	if (pthread_create(&s.thread, NULL, sourceThread, NULL) != 0) {
		fyneWlFinishDrag();
		return -1;
	}
	s.threadRunning = 1;
	return 0;
}

void fyneWlFinishDrag(void) {
	__atomic_store_n(&s.stop, 1, __ATOMIC_SEQ_CST);
	if (s.threadRunning) {
		if (s.wake[1] >= 0) {
			(void)!write(s.wake[1], "x", 1);
		}
		pthread_join(s.thread, NULL);
		s.threadRunning = 0;
	}
	if (s.source) {
		wl_data_source_destroy(s.source);
	}
	if (s.icon) {
		wl_surface_destroy(s.icon);
	}
	if (s.buffer) {
		wl_buffer_destroy(s.buffer);
	}
	if (s.pixels) {
		munmap(s.pixels, s.pixelsSize);
	}
	if (s.queue) {
		wl_event_queue_destroy(s.queue);
	}
	for (int i = 0; i < s.count; i++) {
		if (s.mimes) {
			free(s.mimes[i]);
		}
		if (s.data) {
			free(s.data[i]);
		}
	}
	free(s.mimes);
	free(s.data);
	free(s.lens);
	if (s.wake[0] >= 0) {
		close(s.wake[0]);
	}
	if (s.wake[1] >= 0) {
		close(s.wake[1]);
	}
	if (g.dpy) {
		wl_display_flush(g.dpy);
	}
	memset(&s, 0, sizeof(s));
	s.wake[0] = s.wake[1] = -1;
}

void fyneWlShutdown(void) {
	if (!g.dpy) {
		return;
	}
	fyneWlFinishDrag();
	endDrag();
	while (g.offers) {
		FyWlOffer *o = g.offers;
		g.offers = o->next;
		freeOffer(o);
	}
	if (g.glfwDevice) {
		wl_data_device_destroy(g.glfwDevice);
	}
	if (g.device && !g.shared) { // when shared, GLFW destroys it on termination
		if (g.managerVersion >= 2) {
			wl_data_device_release(g.device);
		} else {
			wl_data_device_destroy(g.device);
		}
	}
	if (g.pointer) {
		wl_pointer_destroy(g.pointer);
	}
	if (g.manager) {
		wl_data_device_manager_destroy(g.manager);
	}
	if (g.seat) {
		wl_seat_destroy(g.seat);
	}
	if (g.compositor) {
		wl_compositor_destroy(g.compositor);
	}
	if (g.shm) {
		wl_shm_destroy(g.shm);
	}
	wl_display_flush(g.dpy);
	memset(&g, 0, sizeof(g));
}
