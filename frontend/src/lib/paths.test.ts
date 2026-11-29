import { namedFolder } from './paths.ts'

// Runs with `node --test src/lib/paths.test.ts`; covers finding the folder row a server error names after cleaning its path.

const failed = 'Movie folder "/nonexistent/movies" could not be created; check that the server can write there'
if (namedFolder(['/media/movies', '/nonexistent/movies/'], failed) !== 1) throw new Error('a trailing slash must still find the row')
if (namedFolder(['//nonexistent//movies/./'], failed) !== 0) throw new Error('doubled slashes and dots must still find the row')
if (namedFolder(['/media/music', '//music/'], 'Music folder "//music/" could not be created') !== 1) throw new Error('a path the server names as typed must find the row')
if (namedFolder(['/nonexistent/movies-old', ''], failed) !== -1) throw new Error('a different folder must not be marked')
