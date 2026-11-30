# RTX 3060 game runner and RTX 3090 Ti agent GPU: installation plan

Status: proposed; the owner clarified that the RTX 3060 has 12 GB and is intended for a dedicated game runner. The installed RTX 3090 Ti is intended for Carl and all local agent work. The RTX 3060 is not installed. No power, driver, display, or model configuration has been changed.

The owner plans to do the physical installation on the coming weekend (2026-12-05/06). Recheck the host after that; do not assume installation has happened.

## Observed host state (2026-11-30)

- MSI B450-A PRO MAX (MS-7B86), Linux 6.12.118+deb13-amd64.
- RTX 3090 Ti at PCI bus `26:00.0`, NVIDIA driver 620.70.10, 24,564 MiB VRAM, 450 W configured power limit.
- The NVIDIA kernel driver is loaded. `lspci` and `nvidia-smi` show only one GPU today.
- The board has a primary PCIe 3.0 x16 slot (PCI_E1) and a second physical x16 slot (PCI_E4) wired as PCIe 2.0 x4. MSI says PCI_E4 drops to x1 when E2, E3, or E5 is occupied. Source: https://www.msi.com/Motherboard/B450-A-PRO-MAX/Specification
- NVIDIA lists RTX 3060 reference board power at 170 W; actual card size, connector, and power may differ by vendor. Source: https://www.nvidia.com/en-us/geforce/graphics-cards/30-series/rtx-3060-3060ti/

## Before hardware installation

1. Identify the exact 12 GB RTX 3060 board model, its slot width and power connector. Check that the 3090 Ti does not block PCI_E4, that the case has enough slots and airflow, and that the card clears cables and drives.
2. Read the PSU label for make/model and wattage; check available **native** PCIe power leads and the existing 3090 Ti connector arrangement. The GPUs' reference board powers alone sum to about 620 W, before CPU, drives, fans, transients, and power-supply headroom. Do not infer adequacy from wattage alone or use an improvised power adapter.
3. Shut down, disconnect AC, discharge, and install the card with its required power cable. The owner performs the physical installation. After it enumerates, move the gaming display connection to the 3060 if the desktop/game runner should render there; verify the desktop still starts before changing persistent session settings.

## After installation

1. Verify both cards enumerate with `lspci -nn | rg -i 'vga|3d|display'` and `nvidia-smi --query-gpu=index,uuid,name,pci.bus_id,memory.total,power.limit --format=csv`.
2. Use GPU UUIDs or stable PCI bus IDs in scripts; index numbers can change after reboot. Record a fresh before/after snapshot in a new task note.
3. Run a small Ollama/Carl inference and verify its process remains on the 3090 Ti. Run a small game workload and verify its process is on the 3060. Inspect `nvidia-smi` process placement, memory, temperature, and power under both workloads. The 3060's 12 GB is for the game runner, not Carl model placement.
4. If process placement needs explicit control, scope a supervised coding worker to add reproducible per-process GPU selection with GPU UUIDs, logs, health checks, and rollback commands. Test the installed Ollama, display server, and game launcher behavior before changing user services or session settings. No service configuration is changed by this plan.

## Open physical facts

Exact RTX 3060 board model/thickness, PSU model/wattage, free PCIe leads, case clearance, and occupied PCIe x1 slots require the owner to inspect the machine. These decide whether two-card installation is safe. The game launch method and display connection determine how to pin game rendering to the 3060.
