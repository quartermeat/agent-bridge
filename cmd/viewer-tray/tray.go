//go:build linux && cgo

package main

/*
#cgo pkg-config: x11 xfixes
#include <X11/Xlib.h>
#include <X11/Xutil.h>
#include <X11/Xatom.h>
#include <X11/extensions/Xfixes.h>
#include <stdio.h>
#include <stdlib.h>

static Display *display;
static Window icon;
static Atom selection;
static int fixes;

static void dock(void) {
 Window owner = XGetSelectionOwner(display, selection);
 if (!owner) return;
 XEvent e = {0};
 e.xclient.type = ClientMessage;
 e.xclient.window = owner;
 e.xclient.message_type = XInternAtom(display, "_NET_SYSTEM_TRAY_OPCODE", False);
 e.xclient.format = 32;
 e.xclient.data.l[0] = CurrentTime;
 e.xclient.data.l[1] = 0; // SYSTEM_TRAY_REQUEST_DOCK
 e.xclient.data.l[2] = icon;
 XSendEvent(display, owner, False, NoEventMask, &e);
 XFlush(display);
}

static int initIcon(void) {
 display=XOpenDisplay(NULL);
 if (!display) return 0;
 int err;
 if (!XFixesQueryExtension(display, &fixes, &err)) return 0;
 char name[64];
 snprintf(name,sizeof name,"_NET_SYSTEM_TRAY_S%d",DefaultScreen(display));
 selection=XInternAtom(display,name,False);
 Window root=DefaultRootWindow(display);
 icon=XCreateSimpleWindow(display,root,0,0,24,24,0,0,0x153047);
 XStoreName(display,icon,"Agent Viewer");
 XClassHint hint={"agent-bridge-viewer","Agent Viewer"};
 XSetClassHint(display,icon,&hint);
 XChangeProperty(display,icon,XInternAtom(display,"_NET_WM_NAME",False),
  XInternAtom(display,"UTF8_STRING",False),8,PropModeReplace,(unsigned char *)"Agent Viewer",12);
 XSelectInput(display,icon,ExposureMask|ButtonPressMask|StructureNotifyMask);
 Atom info=XInternAtom(display,"_XEMBED_INFO",False);
 unsigned long data[]={0,1}; // protocol version 0, XEMBED_MAPPED
 XChangeProperty(display,icon,info,info,32,PropModeReplace,(unsigned char *)data,2);
 XFixesSelectSelectionInput(display,root,selection,XFixesSetSelectionOwnerNotifyMask);
 dock();
 return 1;
}

static void awaitClick(void) {
 for (;;) {
  XEvent e;
  XNextEvent(display,&e);
  if (e.type==fixes+XFixesSelectionNotify) dock();
  if (e.type==DestroyNotify) exit(1); // restart if tray host destroyed our window
  if (e.type==ButtonPress && e.xbutton.button==Button1) return;
  if (e.type==Expose) {
   XWindowAttributes a;
   XGetWindowAttributes(display,icon,&a);
   int size=a.width<a.height?a.width:a.height;
   GC gc=DefaultGC(display,DefaultScreen(display));
   XSetForeground(display,gc,0x5ce5be);
   XSetLineAttributes(display,gc,2,LineSolid,CapRound,JoinRound);
   int path[][2]={{2,13},{7,13},{10,5},{14,19},{17,11},{22,11}};
   for(int i=1;i<6;i++)
    XDrawLine(display,icon,gc,path[i-1][0]*size/24,path[i-1][1]*size/24,
              path[i][0]*size/24,path[i][1]*size/24);
  }
 }
}
*/
import "C"

import "log"

func tray(events chan<- event, ready chan<- struct{}) {
	if C.initIcon() == 0 {
		log.Fatal("Agent Viewer requires X11 and XFixes")
	}
	close(ready)
	for {
		C.awaitClick()
		events <- event{action: toggle}
	}
}
