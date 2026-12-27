// Package console puts a desktop-ui window on a screen with no window
// system: its frames go to the graphics card through KMS (Output), and a
// window system of its own (System, registered with desktop-ui's
// platform.Register) gives desktop-ui that window. The Terminal
// Workspace's own console (cmd/terminal-workspace-console) is built on it.
// Linux only.
package console
