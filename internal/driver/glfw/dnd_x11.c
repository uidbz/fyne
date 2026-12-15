//go:build (linux || freebsd || openbsd || netbsd) && !wasm && !test_web_driver && !no_native_dnd && (x11 || !wayland)

#include "dnd_x11.h"

#include <X11/Xatom.h>
#include <X11/Xlib.h>
#include <errno.h>
#include <poll.h>
#include <pthread.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <unistd.h>

#include "_cgo_export.h"

#define XDND_VERSION 5
#define FETCH_TIMEOUT_MS 2000

// Xlib is used from the main thread and our event thread. GLFW calls
// XInitThreads before it opens its own connection, which happens before ours.
static Display *dpy;
static Window root;
static pthread_t thread;
static int threadRunning;
static int wake[2] = {-1, -1};
static pthread_mutex_t mu = PTHREAD_MUTEX_INITIALIZER;
static pthread_cond_t fetched = PTHREAD_COND_INITIALIZER;

static struct {
	Atom aware, proxy, enter, position, status, leave, drop, finished, selection, typeList;
	Atom copy, move, link, targets, timestamp, incr, atomPair, data;
} a;

// -- drop targets: one per attached GLFW window --

typedef struct Target {
	Window window; // GLFW's window
	Window proxy;  // ours, receiving the XDND messages
	Window source; // the window of the drag over us, or 0
	int version;
	Time time; // of the last position or drop
	struct Target *next;
} Target;

static Target *targets;

static Target *targetFor(Window w) {
	for (Target *t = targets; t; t = t->next) {
		if (t->window == w || t->proxy == w) {
			return t;
		}
	}
	return NULL;
}

// a conversion of the drag data, waited for by the main thread
static struct {
	Window window;
	Atom target;
	int active, done, incr;
	unsigned char *data;
	size_t len, cap;
} fetch;

// -- the drag source --

static struct {
	Window window;
	int count;
	Atom *targets;
	unsigned char **data;
	size_t *lens;

	Window target, targetProxy;
	int version;
	int waiting; // for the XdndStatus of our last position
	int pending; // a newer position to send once it arrives
	int pendingX, pendingY;
	Atom pendingAction;
	int accepted;
	Atom action;
	int dropped;
} s;

unsigned long fyneX11Atom(const char *name) {
	return dpy ? XInternAtom(dpy, name, False) : 0;
}

char *fyneX11AtomName(unsigned long atom) {
	if (!dpy || !atom) {
		return NULL;
	}
	char *name = XGetAtomName(dpy, atom);
	if (!name) {
		return NULL;
	}
	char *copy = strdup(name);
	XFree(name);
	return copy;
}

static void xsend(Window to, Window window, Atom type, long l0, long l1, long l2, long l3, long l4) {
	XEvent ev;
	memset(&ev, 0, sizeof(ev));
	ev.xclient.type = ClientMessage;
	ev.xclient.display = dpy;
	ev.xclient.window = window;
	ev.xclient.message_type = type;
	ev.xclient.format = 32;
	ev.xclient.data.l[0] = l0;
	ev.xclient.data.l[1] = l1;
	ev.xclient.data.l[2] = l2;
	ev.xclient.data.l[3] = l3;
	ev.xclient.data.l[4] = l4;
	XSendEvent(dpy, to, False, NoEventMask, &ev);
	XFlush(dpy);
}

// windowProperty reads a format 32 property of the given type, as longs.
static unsigned long *windowProperty(Window w, Atom property, Atom type, unsigned long *count) {
	Atom actual;
	int format;
	unsigned long items, after;
	unsigned char *data = NULL;
	*count = 0;
	if (XGetWindowProperty(dpy, w, property, 0, 4096, False, type, &actual, &format, &items, &after, &data) != Success) {
		return NULL;
	}
	if (actual != type || format != 32 || items == 0) {
		if (data) {
			XFree(data);
		}
		return NULL;
	}
	*count = items;
	return (unsigned long *)data; // format 32 data is an array of long, XFree it
}

// -- events, on the X thread --

static void handleEnter(Target *t, XClientMessageEvent *e) {
	Window source = e->data.l[0];
	int version = (unsigned long)e->data.l[1] >> 24;
	unsigned long count = 0, *list = NULL;
	Atom inline3[3];
	Atom *types = inline3;

	if (e->data.l[1] & 1) {
		list = windowProperty(source, a.typeList, XA_ATOM, &count);
		types = (Atom *)list;
	} else {
		for (int i = 0; i < 3; i++) {
			if (e->data.l[2 + i]) {
				inline3[count++] = e->data.l[2 + i];
			}
		}
	}

	char **names = calloc(count ? count : 1, sizeof(char *));
	int n = 0;
	for (unsigned long i = 0; names && i < count; i++) {
		char *name = fyneX11AtomName(types[i]);
		if (name) {
			names[n++] = name;
		}
	}
	if (list) {
		XFree(list);
	}

	pthread_mutex_lock(&mu);
	t->source = source;
	t->version = version < XDND_VERSION ? version : XDND_VERSION;
	pthread_mutex_unlock(&mu);
	if (version >= 3 && names) {
		fyneX11GoEnter(t->window, names, n);
	}
	for (int i = 0; i < n; i++) {
		free(names[i]);
	}
	free(names);
}

static void handleTargetMessage(Target *t, XClientMessageEvent *e) {
	if (e->message_type == a.enter) {
		handleEnter(t, e);
		return;
	}
	if ((Window)e->data.l[0] != t->source) {
		return; // not the drag we know about
	}

	if (e->message_type == a.position) {
		pthread_mutex_lock(&mu);
		t->time = e->data.l[3];
		pthread_mutex_unlock(&mu);
		int x = ((unsigned long)e->data.l[2] >> 16) & 0xffff, y = (unsigned long)e->data.l[2] & 0xffff;
		Atom action = t->version >= 2 ? (Atom)e->data.l[4] : a.copy;
		fyneX11GoPosition(t->window, x, y, action);
	} else if (e->message_type == a.leave) {
		pthread_mutex_lock(&mu);
		t->source = 0;
		pthread_mutex_unlock(&mu);
		fyneX11GoLeave(t->window);
	} else if (e->message_type == a.drop) {
		pthread_mutex_lock(&mu);
		if (t->version >= 1) {
			t->time = e->data.l[2];
		}
		pthread_mutex_unlock(&mu);
		fyneX11GoDrop(t->window);
	}
}

static void fetchAppend(const unsigned char *data, size_t len) {
	if (fetch.len + len > fetch.cap) {
		size_t cap = fetch.cap ? fetch.cap : 4096;
		while (cap < fetch.len + len) {
			cap *= 2;
		}
		unsigned char *bigger = realloc(fetch.data, cap);
		if (!bigger) {
			return;
		}
		fetch.data = bigger;
		fetch.cap = cap;
	}
	memcpy(fetch.data + fetch.len, data, len);
	fetch.len += len;
}

// readFetchProperty reads (and deletes) the conversion property. It returns
// the number of bytes read, or -1 on failure.
static long readFetchProperty(Atom *type) {
	long total = 0, offset = 0;
	for (;;) {
		int format;
		unsigned long items, after;
		unsigned char *data = NULL;
		if (XGetWindowProperty(dpy, fetch.window, a.data, offset, 65536, False, AnyPropertyType, type, &format, &items,
		                       &after, &data) != Success) {
			return -1;
		}
		if (*type == a.incr) {
			if (data) {
				XFree(data);
			}
			break;
		}
		size_t bytes = items * (format == 32 ? sizeof(long) : format / 8);
		if (data && bytes) {
			fetchAppend(data, bytes);
			total += bytes;
		}
		if (data) {
			XFree(data);
		}
		offset += format == 32 ? (long)items : (long)((bytes + 3) / 4); // offsets count 32 bit units
		if (after == 0) {
			break;
		}
	}
	XDeleteProperty(dpy, fetch.window, a.data);
	XFlush(dpy);
	return total;
}

static void fetchDone(int ok) {
	if (!ok) {
		free(fetch.data);
		fetch.data = NULL;
		fetch.len = fetch.cap = 0;
	}
	fetch.done = 1;
	pthread_cond_broadcast(&fetched);
}

static void handleSelectionNotify(XSelectionEvent *e) {
	pthread_mutex_lock(&mu);
	if (fetch.active && !fetch.done && e->requestor == fetch.window && e->target == fetch.target) {
		if (e->property == None) {
			fetchDone(0);
		} else {
			Atom type = None;
			long n = readFetchProperty(&type);
			if (n < 0) {
				fetchDone(0);
			} else if (type == a.incr) {
				fetch.incr = 1; // the data follows in PropertyNewValue chunks
				XDeleteProperty(dpy, fetch.window, a.data);
				XFlush(dpy);
			} else {
				fetchDone(1);
			}
		}
	}
	pthread_mutex_unlock(&mu);
}

static void handlePropertyNotify(XPropertyEvent *e) {
	pthread_mutex_lock(&mu);
	if (fetch.active && !fetch.done && fetch.incr && e->window == fetch.window && e->atom == a.data &&
	    e->state == PropertyNewValue) {
		Atom type = None;
		long n = readFetchProperty(&type);
		if (n <= 0) {
			fetchDone(n == 0); // a zero length chunk ends the transfer
		}
	}
	pthread_mutex_unlock(&mu);
}

static void sendPosition(int x, int y, Atom action) {
	xsend(s.targetProxy, s.target, a.position, s.window, 0, ((long)x << 16) | (y & 0xffff), CurrentTime,
	     s.version >= 2 ? (long)action : 0);
	s.waiting = 1;
	s.pending = 0;
}

static void handleSourceMessage(XClientMessageEvent *e) {
	pthread_mutex_lock(&mu);
	if ((Window)e->data.l[0] != s.target) {
		pthread_mutex_unlock(&mu);
		return;
	}
	if (e->message_type == a.status) {
		s.accepted = e->data.l[1] & 1;
		s.action = s.accepted ? (Atom)e->data.l[4] : None;
		s.waiting = 0;
		if (s.pending && !s.dropped) {
			sendPosition(s.pendingX, s.pendingY, s.pendingAction);
		}
		pthread_mutex_unlock(&mu);
		return;
	}
	if (e->message_type == a.finished && s.dropped) {
		int accepted = s.version >= 5 ? (e->data.l[1] & 1) : s.accepted;
		Atom action = s.version >= 5 ? (Atom)e->data.l[2] : s.action;
		if (accepted && action == None) {
			action = s.action;
		}
		s.target = 0;
		pthread_mutex_unlock(&mu);
		fyneX11GoSourceFinished(accepted, action);
		return;
	}
	pthread_mutex_unlock(&mu);
}

static void handleSelectionRequest(XSelectionRequestEvent *e) {
	XEvent reply;
	memset(&reply, 0, sizeof(reply));
	reply.xselection.type = SelectionNotify;
	reply.xselection.display = dpy;
	reply.xselection.requestor = e->requestor;
	reply.xselection.selection = e->selection;
	reply.xselection.target = e->target;
	reply.xselection.time = e->time;
	reply.xselection.property = None;
	Atom property = e->property != None ? e->property : e->target; // obsolete clients pass None

	pthread_mutex_lock(&mu);
	if (e->selection == a.selection && e->owner == s.window && s.count > 0) {
		if (e->target == a.targets) {
			long *list = calloc(s.count + 2, sizeof(long));
			if (list) {
				int n = 0;
				list[n++] = a.targets;
				list[n++] = a.timestamp;
				for (int i = 0; i < s.count; i++) {
					list[n++] = s.targets[i];
				}
				XChangeProperty(dpy, e->requestor, property, XA_ATOM, 32, PropModeReplace, (unsigned char *)list, n);
				free(list);
				reply.xselection.property = property;
			}
		} else if (e->target == a.timestamp) {
			long now = CurrentTime;
			XChangeProperty(dpy, e->requestor, property, XA_INTEGER, 32, PropModeReplace, (unsigned char *)&now, 1);
			reply.xselection.property = property;
		} else {
			long max = XExtendedMaxRequestSize(dpy);
			if (max == 0) {
				max = XMaxRequestSize(dpy);
			}
			for (int i = 0; i < s.count; i++) {
				if (s.targets[i] == e->target && (long)s.lens[i] < max * 4 - 1024) {
					XChangeProperty(dpy, e->requestor, property, e->target, 8, PropModeReplace, s.data[i],
					                (int)s.lens[i]);
					reply.xselection.property = property;
					break;
				}
			}
		}
	}
	pthread_mutex_unlock(&mu);

	// the data is in place before the requestor hears about it
	XSendEvent(dpy, e->requestor, False, NoEventMask, &reply);
	XFlush(dpy);
}

static void handleEvent(XEvent *ev) {
	switch (ev->type) {
	case ClientMessage: {
		// Messages sent through a proxy name the target window, not the proxy.
		Target *t = targetFor(ev->xclient.window);
		if (t) {
			handleTargetMessage(t, &ev->xclient);
		} else if (s.window && ev->xclient.window == s.window) {
			handleSourceMessage(&ev->xclient);
		}
		break;
	}
	case SelectionNotify:
		handleSelectionNotify(&ev->xselection);
		break;
	case PropertyNotify:
		handlePropertyNotify(&ev->xproperty);
		break;
	case SelectionRequest:
		handleSelectionRequest(&ev->xselectionrequest);
		break;
	}
}

static void *eventThread(void *arg) {
	int fd = ConnectionNumber(dpy);
	while (__atomic_load_n(&threadRunning, __ATOMIC_SEQ_CST)) {
		while (XPending(dpy)) {
			XEvent ev;
			XNextEvent(dpy, &ev);
			handleEvent(&ev);
		}
		struct pollfd pfd[2] = {{fd, POLLIN, 0}, {wake[0], POLLIN, 0}};
		if (poll(pfd, 2, 1000) > 0 && (pfd[1].revents & POLLIN)) {
			char buf[16];
			(void)!read(wake[0], buf, sizeof(buf));
		}
	}
	return NULL;
}

// -- setup --

int fyneX11Init(void) {
	if (dpy) {
		return 0;
	}
	dpy = XOpenDisplay(NULL);
	if (!dpy) {
		return -1;
	}
	root = DefaultRootWindow(dpy);

	const char *names[] = {"XdndAware",       "XdndProxy",      "XdndEnter",       "XdndPosition", "XdndStatus",
	                       "XdndLeave",       "XdndDrop",       "XdndFinished",    "XdndSelection", "XdndTypeList",
	                       "XdndActionCopy",  "XdndActionMove", "XdndActionLink",  "TARGETS",      "TIMESTAMP",
	                       "INCR",            "ATOM_PAIR",      "FYNE_DND_DATA"};
	Atom atoms[18];
	XInternAtoms(dpy, (char **)names, 18, False, atoms);
	Atom *dst[] = {&a.aware, &a.proxy,     &a.enter,     &a.position, &a.status, &a.leave,
	               &a.drop,  &a.finished,  &a.selection, &a.typeList, &a.copy,   &a.move,
	               &a.link,  &a.targets,   &a.timestamp, &a.incr,     &a.atomPair, &a.data};
	for (int i = 0; i < 18; i++) {
		*dst[i] = atoms[i];
	}

	if (pipe(wake) != 0) {
		XCloseDisplay(dpy);
		dpy = NULL;
		return -1;
	}
	threadRunning = 1;
	if (pthread_create(&thread, NULL, eventThread, NULL) != 0) {
		threadRunning = 0;
		close(wake[0]);
		close(wake[1]);
		XCloseDisplay(dpy);
		dpy = NULL;
		return -1;
	}
	return 0;
}

void fyneX11Shutdown(void) {
	if (!dpy) {
		return;
	}
	fyneX11SourceEnd();
	__atomic_store_n(&threadRunning, 0, __ATOMIC_SEQ_CST);
	(void)!write(wake[1], "x", 1);
	pthread_join(thread, NULL);
	while (targets) {
		fyneX11Detach(targets->window);
	}
	if (s.window) {
		XDestroyWindow(dpy, s.window);
		s.window = 0;
	}
	XCloseDisplay(dpy);
	dpy = NULL;
	close(wake[0]);
	close(wake[1]);
	wake[0] = wake[1] = -1;
}

static Window createHiddenWindow(void) {
	XSetWindowAttributes attrs;
	attrs.event_mask = PropertyChangeMask;
	attrs.override_redirect = True;
	return XCreateWindow(dpy, root, -100, -100, 1, 1, 0, CopyFromParent, InputOnly, CopyFromParent,
	                     CWEventMask | CWOverrideRedirect, &attrs);
}

int fyneX11Attach(unsigned long window) {
	if (!dpy || !window) {
		return -1;
	}
	Target *t = calloc(1, sizeof(Target));
	if (!t) {
		return -1;
	}
	t->window = window;
	t->proxy = createHiddenWindow();

	long version = XDND_VERSION;
	XChangeProperty(dpy, t->proxy, a.aware, XA_ATOM, 32, PropModeReplace, (unsigned char *)&version, 1);
	XChangeProperty(dpy, t->proxy, a.proxy, XA_WINDOW, 32, PropModeReplace, (unsigned char *)&t->proxy, 1);
	XChangeProperty(dpy, window, a.proxy, XA_WINDOW, 32, PropModeReplace, (unsigned char *)&t->proxy, 1);
	XFlush(dpy);

	pthread_mutex_lock(&mu);
	t->next = targets;
	targets = t;
	pthread_mutex_unlock(&mu);
	return 0;
}

void fyneX11Detach(unsigned long window) {
	pthread_mutex_lock(&mu);
	Target *t = NULL;
	for (Target **p = &targets; *p; p = &(*p)->next) {
		if ((*p)->window == window) {
			t = *p;
			*p = t->next;
			break;
		}
	}
	pthread_mutex_unlock(&mu);
	if (!t) {
		return;
	}
	XDestroyWindow(dpy, t->proxy); // GLFW's window is destroyed next, with its properties
	XFlush(dpy);
	free(t);
}

// -- drags into our windows --

void fyneX11ToWindow(unsigned long window, int rootX, int rootY, int *x, int *y) {
	Window child;
	*x = rootX;
	*y = rootY;
	XTranslateCoordinates(dpy, root, window, rootX, rootY, x, y, &child);
}

void fyneX11Status(unsigned long window, unsigned long action) {
	pthread_mutex_lock(&mu);
	Target *t = targetFor(window);
	Window source = t ? t->source : 0;
	int version = t ? t->version : 0;
	pthread_mutex_unlock(&mu);
	if (!source) {
		return;
	}
	// bit 1: keep sending positions, our targets are objects within the window
	xsend(source, source, a.status, window, (action ? 1 : 0) | 2, 0, 0, version >= 2 ? (long)action : 0);
}

unsigned char *fyneX11Fetch(unsigned long window, const char *target, size_t *len) {
	*len = 0;
	pthread_mutex_lock(&mu);
	Target *t = targetFor(window);
	if (!t || !t->source || fetch.active) {
		pthread_mutex_unlock(&mu);
		return NULL;
	}
	memset(&fetch, 0, sizeof(fetch));
	fetch.active = 1;
	fetch.window = t->proxy;
	fetch.target = XInternAtom(dpy, target, False);
	Time time = t->time ? t->time : CurrentTime;
	XConvertSelection(dpy, a.selection, fetch.target, a.data, t->proxy, time);
	XFlush(dpy);

	struct timespec deadline;
	clock_gettime(CLOCK_REALTIME, &deadline);
	deadline.tv_sec += FETCH_TIMEOUT_MS / 1000;
	size_t progress = 0;
	while (!fetch.done) {
		if (pthread_cond_timedwait(&fetched, &mu, &deadline) == ETIMEDOUT) {
			if (fetch.incr && fetch.len > progress) {
				progress = fetch.len; // an incremental transfer is still going
				deadline.tv_sec += FETCH_TIMEOUT_MS / 1000;
				continue;
			}
			free(fetch.data);
			fetch.data = NULL;
			break;
		}
	}
	unsigned char *data = fetch.data;
	if (data) {
		*len = fetch.len;
	}
	memset(&fetch, 0, sizeof(fetch));
	pthread_mutex_unlock(&mu);
	return data;
}

void fyneX11Finished(unsigned long window, int accepted, unsigned long action) {
	pthread_mutex_lock(&mu);
	Target *t = targetFor(window);
	Window source = t ? t->source : 0;
	int version = t ? t->version : 0;
	if (t) {
		t->source = 0;
	}
	pthread_mutex_unlock(&mu);
	if (!source || version < 2) {
		return;
	}
	xsend(source, source, a.finished, window, accepted ? 1 : 0, accepted ? (long)action : 0, 0, 0);
}

// -- drags from our windows --

static void freeSourceData(void) {
	for (int i = 0; i < s.count; i++) {
		free(s.data[i]);
	}
	free(s.targets);
	free(s.data);
	free(s.lens);
	s.targets = NULL;
	s.data = NULL;
	s.lens = NULL;
	s.count = 0;
}

int fyneX11SourceBegin(int count, char **names, unsigned char **data, size_t *lens) {
	if (!dpy || count <= 0) {
		return -1;
	}
	if (!s.window) {
		s.window = createHiddenWindow();
	}

	pthread_mutex_lock(&mu);
	freeSourceData();
	s.targets = calloc(count, sizeof(Atom));
	s.data = calloc(count, sizeof(unsigned char *));
	s.lens = calloc(count, sizeof(size_t));
	if (!s.targets || !s.data || !s.lens) {
		freeSourceData();
		pthread_mutex_unlock(&mu);
		return -1;
	}
	for (int i = 0; i < count; i++) {
		s.data[i] = malloc(lens[i] ? lens[i] : 1);
		if (!s.data[i]) {
			s.count = i;
			freeSourceData();
			pthread_mutex_unlock(&mu);
			return -1;
		}
		memcpy(s.data[i], data[i], lens[i]);
		s.lens[i] = lens[i];
	}
	s.count = count;
	XInternAtoms(dpy, names, count, False, s.targets);
	s.target = s.targetProxy = 0;
	s.waiting = s.pending = s.accepted = s.dropped = 0;
	s.action = None;

	long *list = calloc(count, sizeof(long));
	if (list) {
		for (int i = 0; i < count; i++) {
			list[i] = s.targets[i];
		}
		XChangeProperty(dpy, s.window, a.typeList, XA_ATOM, 32, PropModeReplace, (unsigned char *)list, count);
		free(list);
	}
	XSetSelectionOwner(dpy, a.selection, s.window, CurrentTime);
	XFlush(dpy);
	pthread_mutex_unlock(&mu);
	return XGetSelectionOwner(dpy, a.selection) == s.window ? 0 : -1;
}

void fyneX11ToRoot(unsigned long window, int x, int y, int *rootX, int *rootY) {
	Window child;
	*rootX = x;
	*rootY = y;
	XTranslateCoordinates(dpy, window, root, x, y, rootX, rootY, &child);
}

// awareVersion returns the XDND version supported by w, or 0, following its
// XdndProxy property if it has a valid one.
static int awareVersion(Window w, Window *proxy) {
	*proxy = w;
	unsigned long count;
	unsigned long *p = windowProperty(w, a.proxy, XA_WINDOW, &count);
	if (p) {
		Window candidate = p[0];
		XFree(p);
		unsigned long *back = windowProperty(candidate, a.proxy, XA_WINDOW, &count);
		if (back && back[0] == candidate) {
			*proxy = candidate; // a proxy must point to itself
		}
		if (back) {
			XFree(back);
		}
	}

	unsigned long *version = windowProperty(*proxy, a.aware, XA_ATOM, &count);
	if (!version) {
		return 0;
	}
	int v = (int)version[0];
	XFree(version);
	return v;
}

unsigned long fyneX11SourceTarget(int rootX, int rootY, int *version, unsigned long *proxy) {
	*version = 0;
	*proxy = 0;
	if (!dpy) {
		return 0;
	}
	Window w = root;
	for (int depth = 0; depth < 32; depth++) {
		int x, y;
		Window child = None;
		if (!XTranslateCoordinates(dpy, root, w, rootX, rootY, &x, &y, &child)) {
			return 0;
		}
		if (w != root) {
			Window p;
			int v = awareVersion(w, &p);
			if (v >= 3) {
				*version = v < XDND_VERSION ? v : XDND_VERSION;
				*proxy = p;
				return w;
			}
		}
		if (child == None) {
			return 0;
		}
		w = child;
	}
	return 0;
}

static void sendEnter(void) {
	long l1 = ((long)s.version << 24) | (s.count > 3 ? 1 : 0);
	long t[3] = {0, 0, 0};
	for (int i = 0; i < 3 && i < s.count; i++) {
		t[i] = s.targets[i];
	}
	xsend(s.targetProxy, s.target, a.enter, s.window, l1, t[0], t[1], t[2]);
}

void fyneX11SourceMove(unsigned long target, unsigned long proxy, int version, int rootX, int rootY,
                       unsigned long action) {
	pthread_mutex_lock(&mu);
	if (s.dropped) {
		pthread_mutex_unlock(&mu);
		return;
	}
	if (target != s.target) {
		if (s.target) {
			xsend(s.targetProxy, s.target, a.leave, s.window, 0, 0, 0, 0);
		}
		s.target = target;
		s.targetProxy = proxy;
		s.version = version;
		s.waiting = s.pending = s.accepted = 0;
		s.action = None;
		if (target) {
			sendEnter();
		}
	}
	if (s.target) {
		if (s.waiting) {
			s.pending = 1; // send it when the status for the last one arrives
			s.pendingX = rootX;
			s.pendingY = rootY;
			s.pendingAction = action;
		} else {
			sendPosition(rootX, rootY, action);
		}
	}
	pthread_mutex_unlock(&mu);
}

int fyneX11SourceDrop(void) {
	pthread_mutex_lock(&mu);
	int ok = s.target && s.accepted && !s.dropped;
	if (ok) {
		s.dropped = 1;
		xsend(s.targetProxy, s.target, a.drop, s.window, 0, CurrentTime, 0, 0);
	} else if (s.target) {
		xsend(s.targetProxy, s.target, a.leave, s.window, 0, 0, 0, 0);
		s.target = 0;
	}
	pthread_mutex_unlock(&mu);
	return ok ? 0 : -1;
}

void fyneX11SourceEnd(void) {
	if (!dpy) {
		return;
	}
	pthread_mutex_lock(&mu);
	if (s.target && !s.dropped) {
		xsend(s.targetProxy, s.target, a.leave, s.window, 0, 0, 0, 0);
	}
	s.target = s.targetProxy = 0;
	s.dropped = 0;
	freeSourceData();
	if (s.window && XGetSelectionOwner(dpy, a.selection) == s.window) {
		XSetSelectionOwner(dpy, a.selection, None, CurrentTime);
	}
	XFlush(dpy);
	pthread_mutex_unlock(&mu);
}

// fyneX11SourceAction returns the action the current target accepted.
unsigned long fyneX11SourceAction(void) {
	pthread_mutex_lock(&mu);
	Atom action = s.accepted ? s.action : None;
	pthread_mutex_unlock(&mu);
	return action;
}
