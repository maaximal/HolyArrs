import { describe, expect, it } from 'vitest';
import { loadSaved, loadSort, saveSaved, saveSort } from './table.ts';

function store() {
	const m = new Map<string, string>();
	return { getItem: (k: string) => m.get(k) ?? null, setItem: (k: string, v: string) => void m.set(k, v) };
}

describe('library sort memory', () => {
	it('keeps the sort per library', () => {
		const s = store();
		saveSort(1, 'movie', { key: 'added', dir: 'desc' }, s);
		saveSort(1, 'show', { key: 'name', dir: 'asc' }, s);
		expect(loadSort(1, 'movie', s)).toEqual({ key: 'added', dir: 'desc' });
		expect(loadSort(1, 'show', s)).toEqual({ key: 'name', dir: 'asc' });
		expect(loadSort(1, 'artist', s)).toBeNull();
	});
	it('keeps each member apart on a shared browser', () => {
		const s = store();
		saveSort(1, 'movie', { key: 'name', dir: 'asc' }, s);
		saveSort(2, 'movie', { key: 'size', dir: 'desc' }, s);
		expect(loadSort(1, 'movie', s)).toEqual({ key: 'name', dir: 'asc' });
		expect(loadSort(2, 'movie', s)).toEqual({ key: 'size', dir: 'desc' });
		expect(loadSort(3, 'movie', s)).toBeNull();
	});
	it('survives bad storage', () => {
		expect(loadSort(1, 'movie', { getItem: () => '{oops' })).toBeNull();
		expect(loadSort(1, 'movie', { getItem: () => { throw new Error('blocked'); } })).toBeNull();
	});
	it('saves the sort with a custom filter and drops a bad one', () => {
		const s = store();
		saveSaved(1, 'movie', [{ name: 'Big', filter: { status: 'all', kept: 'any', asker: 'anyone', series: 0, codec: '', subs: false, watched: false, folder: 0 }, sort: { key: 'size', dir: 'desc' } }], s);
		expect(loadSaved(1, 'movie', s)[0].sort).toEqual({ key: 'size', dir: 'desc' });
		s.setItem('holyarrs.library-filters.1.movie', JSON.stringify([{ name: 'Old', filter: {} }, { name: 'Bad', filter: {}, sort: { key: 5, dir: 'up' } }]));
		const l = loadSaved(1, 'movie', s);
		expect(l[0].sort).toBeUndefined();
		expect(l[1].sort).toBeUndefined();
	});
});
