# display

blinux's way to the screen without a window system: the graphics card
through KMS (`kms`), the devices logind lends a session (`seat`), and mice
read from their devices (`mouse`), and the password checked at a lock
screen (`pam`, through the system's PAM, loaded while running). The Terminal Workspace's own console
(`../workspace/cmd/terminal-workspace-console`) uses them; clinux's display
came with `kms` and `seat` and is to import them from here, since blinux is
under clinux; clinux's lock checks passwords with `pam`. Linux only, but
`pam` builds everywhere (and says where libpam cannot be loaded).
