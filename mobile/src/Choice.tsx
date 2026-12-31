export function Choice({ label, caption, value, change, rows, wide }: {
	caption?: string;
	label: string; value: string; change: (value: string) => void; rows: [string, string, boolean?][]; wide?: boolean;
}) {
	return <label className={wide ? "wide-choice" : undefined} data-anchor={label}>{caption ?? label}
		<select aria-label={label} value={value} onChange={e => change(e.target.value)}>
			{!rows.some(([key]) => key === value) && <option value={value} disabled>{value} · Unavailable</option>}
			{rows.map(([key, name, disabled]) => <option key={key} value={key} disabled={disabled}>{name}</option>)}
		</select>
	</label>;
}
