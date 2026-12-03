export const format_time = (ts: number) => ts ? new Date(ts * 1000).toLocaleString() : "-";

// "12s ago", "5m ago", ...
export const format_ago = (ts: number) => {
	if (!ts) {
		return "never";
	}
	const s = Math.max(0, Math.floor(Date.now() / 1000 - ts));
	if (s < 60) { return `${s}s ago`; }
	if (s < 3600) { return `${Math.floor(s / 60)}m ago`; }
	if (s < 86400) { return `${Math.floor(s / 3600)}h ago`; }
	return `${Math.floor(s / 86400)}d ago`;
};

// "512 B", "1.5 MB", ...
export const format_bytes = (n: number) => {
	const units = ["B", "KB", "MB", "GB", "TB"];
	let i = 0;
	while (n >= 1024 && i < units.length - 1) {
		n /= 1024;
		i++;
	}
	return `${i == 0 ? n : n.toFixed(1)} ${units[i]}`;
};
