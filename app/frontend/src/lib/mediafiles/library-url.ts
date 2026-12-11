// Reads the Library's filters from the page address; odd values fall back to the defaults.
import { copyCodecs } from './copies.ts';
import { filters, type Filter } from './library.ts';
import type { FilterState, Kept } from './table.ts';

export function readFilter(p: Pick<URLSearchParams, 'get'>): FilterState {
	const status = p.get('show') as Filter;
	const kept = p.get('kept') as Kept;
	const asker = p.get('requester');
	const series = Number(p.get('series'));
	const folder = Number(p.get('folder'));
	// Codecs are known for movies only; subtitles for movies and TV shows (never Music).
	const k = p.get('kind');
	const codec = p.get('codec') ?? '';
	return {
		codec: k === 'movie' && codec !== 'all' && (copyCodecs as readonly string[]).includes(codec) ? codec : '',
		subs: (k === 'movie' || k === 'show') && p.get('subs') === 'missing',
		watched: k !== 'artist' && p.get('watched') === 'anyone',
		status: filters.some(([f]) => f === status) ? status : 'all',
		kept: kept === 'on' || kept === 'off' ? kept : 'any',
		asker: asker === 'me' || (asker && /^[1-9]\d*$/.test(asker)) ? asker : 'anyone',
		series: Number.isSafeInteger(series) && series > 0 ? series : 0,
		folder: Number.isSafeInteger(folder) && folder > 0 ? folder : 0
	};
}
