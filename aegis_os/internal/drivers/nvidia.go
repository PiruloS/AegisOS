package drivers

// NVIDIA's own driver (the .run) is NOT offered in 0.8.3. Investigated 12-12 against the real servers:
//
//   - the Tiny Core 15.x x86_64 repo has NO nvidia extension and no kernel headers/build tree (only linux-6.6_api_headers,
//     which are the user-space headers). The .run must compile its module against the full kernel tree;
//   - that tree exists only as the 134 MB linux-6.6.8-patched.txz (about 1.3 GB unpacked) plus config and Module.symvers;
//   - gcc and compiletc are in the repo (gcc 62 MB and about 150 MB of tools), the .run is 271 MB (no-compat32);
//   - so: about 570 MB of downloads, about 2.5 GB of disk while building, a long build on a Celeron;
//   - nothing could be tested here (no QEMU with a real NVIDIA GPU, no way to run the build), the module would live outside
//     the A/B slots and be lost on every system update, and a wrong build can leave the TV without video.
//
// Rule from the owner: if it is not viable, do not do it. The answer is "nvidia_no_disponible". The free path is
// nouveau (id gpu-nvidia-nouveau). Nothing from NVIDIA is stored in the repo or the ISO.

// NvidiaInfo is the answer of drivers_nvidia_info.
type NvidiaInfo struct {
	Viable      bool   `json:"viable"`
	Code        string `json:"code,omitempty"` // nvidia_no_disponible
	Reason      string `json:"reason"`
	Version     string `json:"version"`     // the version that was studied
	SizeMB      int    `json:"size_mb"`     // the .run (no-compat32)
	ExtraMB     int    `json:"extra_mb"`    // kernel source, gcc and tools needed to build
	LicenseURL  string `json:"license_url"` // NVIDIA's license text (not shown or accepted by aegisd)
	Alternative string `json:"alternative"` // candidate id to offer instead
}

// Nvidia returns the fixed answer. It does not look at the hardware.
func Nvidia() NvidiaInfo {
	return NvidiaInfo{
		Viable:  false,
		Code:    CodeNvidiaNone,
		Reason:  "El driver oficial de NVIDIA se compila contra el codigo completo del kernel (134 MB bajados, 1.3 GB abiertos) con gcc, y no se puede probar ni deshacer con seguridad aqui. Usa el driver libre nouveau.",
		Version: "535.183.01", SizeMB: 271, ExtraMB: 300,
		LicenseURL:  "https://download.nvidia.com/XFree86/Linux-x86_64/535.183.01/license.txt",
		Alternative: "gpu-nvidia-nouveau",
	}
}
