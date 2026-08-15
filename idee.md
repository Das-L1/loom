You are an expert Go developer and system architect specializing in Terminal User Interfaces (TUIs) using the Charm ecosystem (Bubble Tea, Lip Gloss, etc. - https://charm.land/).



Your objective is to design and develop a terminal-based node editor. The application will be developed, compiled, and executed natively on a remote Linux machine (accessible as root@192.168.178.85). All system paths, networking, and daemon interactions should assume a native Linux host environment.



Step 1: Reference Analysis

Using your desktop access plugin, analyze the UI conventions, node linking mechanics, and data flow of the following desktop node-based editors on the connected Windows client to inform our TUI design:

\- "F:\\SteamLibrary\\steamapps\\common\\Discord Bot Builder\\1.0.0-preview\\Discord Bot Builder.exe"

\- "F:\\SteamLibrary\\steamapps\\common\\Bot Studio for Discord\\dist\\win-unpacked\\Bot Studio for Discord.exe"



Step 2: Native Linux Environment Scanning

The editor must be environment-aware. Write initialization logic to scan the host Linux system (root@192.168.178.85) for installed hypervisors, container engines, and edge services. Rely on standard Linux sockets (e.g., /var/run/docker.sock) and default configuration paths.



Step 3: Adaptive Use Cases

Based on the system scan, dynamically load specific node modules tailored to the detected infrastructure. Implement node networks for the following use cases if their respective components are detected:

\- Docker: Nodes for container lifecycle management, volume mapping, and log routing.

\- Proxmox VE: Nodes for VM/LXC provisioning, cluster resource balancing, and automated snapshot sequences.

\- Home Automation (Home Assistant/MQTT): Nodes for processing Modbus communications, routing ESP32 telemetry, and managing high-load power states.

\- Local AI Pipelines: Nodes for chaining edge-vision processing, speech-to-text transcription models, and local LLM prompt routing.





Step 4: SSH Canvas Rendering

Ensure the Bubble Tea application architecture properly handles window size events, mouse inputs, and pan-and-zoom node canvas rendering specifically for clients connecting via SSH.



Output the proposed Bubble Tea model architecture (Model, Init, Update, View) that can handle a pan-and-zoom node canvas in the terminal before writing the implementation.

