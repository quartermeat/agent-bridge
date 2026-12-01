# Carl graphical programs on the desktop

The owner uses a visible 4-column × 2-row grid on the primary KDE/KWin X11 desktop. Ordinary agent graphical programs get **one cell**, with at most **eight occupied cells** at a time. Use fullscreen or maximize only when the owner explicitly chooses it for a movie, game, or another named task. Do not move, shrink, close, or focus another window to make room without direction.

The current physical mode is 3440×1440 and the usable desktop area is 3440×1396, so a cell is roughly 860×698. These are observations, not fixed coordinates: query the actual work area and cell occupancy before each launch. KWin's Kröhnkite script manages ordinary tiled windows. A window spanning two cells consumes two. Desktop windows and wallpaper-like skip-taskbar windows do not consume an agent cell. The StarRupture game runs on isolated display `:2`; its view-only VNC viewer on `:0` occupies a normal desktop cell and does not give the game control of desktop input.

```sh
carl desktop
carl gui -- /usr/bin/python3 /home/quartermeat/work/snake-game/main.py
carl desktop
```

`carl desktop` returns JSON with current work area, eight cell bounds, visible windows, occupied cells, and whether one cell is free. `carl gui -- PROGRAM [ARG...]` is the ordinary host GUI launcher: it refuses to launch if the grid is full or status cannot be read, starts the program detached with the current DISPLAY/XAUTHORITY, and returns its PID and private log path. It does not resize or focus existing windows. After launch, query `carl desktop` again and verify the new app appears within one cell. If the app requests fullscreen, spans cells, or refuses to fit, stop and report that to the owner; do not silently change the desktop layout.

When the grid is full, run a headless or offscreen check if that verifies the task, or ask the owner which window to close or replace before opening a visible app. Do not treat an offscreen test as proof that the visible layout fits. Carl can inspect the machine through `run_command`; the dedicated launcher supplies the capacity check and persistent process logging for visible GUI programs.
