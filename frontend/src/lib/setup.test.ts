import { downloadStarted, storageChosen } from './setup.ts'

// Runs with `node --test src/lib/setup.test.ts`; covers when Home's setup checklist counts a step as done.

const empty = { movies: [], series: [], artists: [] }
const wanted = { movies: [{ files: null }, { files: [] }], series: [{ downloaded: 0 }], artists: [{ status: 'wanted' }, { status: 'unmonitored' }] }
if (downloadStarted(empty, []) || downloadStarted(wanted, [])) throw new Error('titles added without a file or a download must keep the checklist')
if (!downloadStarted(wanted, [{ id: 'job' }])) throw new Error('a queued download must end the checklist')
if (!downloadStarted({ ...empty, movies: [{ files: [{}] }] }, [])) throw new Error('a movie with a file must end the checklist')
if (!downloadStarted({ ...empty, series: [{ downloaded: 1 }] }, [])) throw new Error('a downloaded episode must end the checklist')
if (!downloadStarted({ ...empty, artists: [{ status: 'available' }] }, [])) throw new Error('an artist with albums must end the checklist')

if (storageChosen(['/data/library/movies'], '/data/') || storageChosen([], '/data')) throw new Error('the built-in movie folder is not a chosen one')
if (!storageChosen(['/media/movies'], '/data')) throw new Error('a separate media folder counts as chosen')
if (storageChosen(['/media/movies'], undefined)) throw new Error('an unknown data folder must leave the step open')
