import { Loaded, SettingsForm } from '@/components/settings-document'
import { movieSpec, musicSpec, need, tvSpec, useResource, useSettingsDocument, type ResourceSpec } from '@/components/settings-resources'
import { ChoiceSelect, ImportModeSelect, NamingTokens, RootFolders } from '@/components/settings-shared'
import { StatusDot } from '@/components/ui/badge'
import { Switch } from '@/components/ui/checkbox'
import { ErrorNote, Skeleton } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { NumberInput } from '@/components/ui/number-input'
import { SettingsSection } from '@/components/ui/settings-section'
import { Table, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { api, type DownloadStorage } from '@/lib/api'
import { formatBytes } from '@/lib/format'

const movieTokens = [
  { token: '{title}', label: 'Movie title' },
  { token: '{year}', label: 'Release year' },
  { token: '{imdbId}', label: 'IMDb ID' },
  { token: '{quality}', label: 'Release quality' },
  { token: '{original}', label: 'Original release name' },
  { token: '{part}', label: 'Part number for split files' },
]

const tvTokens = [
  { token: '{title}', label: 'Series title' },
  { token: '{year}', label: 'Series year' },
  { token: '{season}', label: 'Season number' },
  { token: '{episode}', label: 'Episode number' },
  { token: '{episodeCode}', label: 'Episode code, such as S01E02' },
  { token: '{episodeTitle}', label: 'Episode title' },
  { token: '{quality}', label: 'Release quality' },
  { token: '{imdbId}', label: 'IMDb ID' },
  { token: '{original}', label: 'Original release name' },
  { token: '{part}', label: 'Part number for split files' },
]

const musicTokens = [
  { token: '{artist}', label: 'Album artist' },
  { token: '{album}', label: 'Album title' },
  { token: '{year}', label: 'Release year' },
  { token: '{type}', label: 'Album, EP, or single' },
  { token: '{track:02}', label: 'Track number, padded' },
  { token: '{disc}', label: 'Disc number' },
  { token: '{title}', label: 'Track title' },
  { token: '{trackArtist}', label: 'Track artist' },
  { token: '{format}', label: 'File format' },
  { token: '{quality}', label: 'Quality' },
]

const availability = [
  { value: 'announced', label: 'Announced' },
  { value: 'released', label: 'Released' },
]

const importHint = 'Hardlinks keep torrents seeding without using extra space.'

const gib = 1024 ** 3

type StorageDraft = { retentionHours: number | null; reserveGB: number | null }

const storageSpec: ResourceSpec<DownloadStorage, StorageDraft> = {
  load: signal => api.getDownloadStorage(signal),
  toDraft: storage => ({ retentionHours: storage.retentionHours, reserveGB: Math.round((storage.reserveBytes / gib) * 10) / 10 }),
  save: draft =>
    api.saveDownloadStorage({
      retentionHours: need(draft.retentionHours, 'Enter between 0 and 8760 hours to keep finished downloads.', 'download-retention', [0, 8760]),
      reserveBytes: Math.round(need(draft.reserveGB, 'Enter between 0 and 1024 GB of free space downloads must leave.', 'download-reserve', [0, 1024]) * gib),
    }),
}

// Settings › Storage & paths: where every library lives and how files are named, on one document with one save bar.
export function StorageSettings({ canWrite }: { canWrite: boolean }) {
  const storage = useResource(storageSpec)
  const movie = useResource(movieSpec)
  const tv = useResource(tvSpec)
  const music = useResource(musicSpec)
  const doc = useSettingsDocument([storage, movie, tv, music])
  const scheduleError = ['movie-poll', 'movie-search', 'tv-poll', 'tv-search'].map(doc.fieldError).find(Boolean)

  return (
    <SettingsForm doc={doc} canWrite={canWrite}>
      <SettingsSection title="Data folder" description="Keep this volume when updating.">
        <Loaded resource={storage} rows={1}>
          {(_, saved) => (
            <div className="space-y-1.5">
              <p className="pt-0.5 font-mono text-[12.5px] break-all">{saved.directory}</p>
              <p className="figures text-[13px] text-muted-foreground">
                Downloads use {formatBytes(saved.usedBytes)} · {formatBytes(saved.freeBytes)} free of {formatBytes(saved.totalBytes)}
              </p>
              {saved.hold && <StatusDot tone="warning" className="text-[13px]">Downloads paused: {saved.hold}</StatusDot>}
            </div>
          )}
        </Loaded>
      </SettingsSection>

      <SettingsSection title="Downloads" description="Working files and free space for Usenet jobs.">
        <Loaded resource={storage} rows={2}>
          {draft => (
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label="Keep finished downloads" htmlFor="download-retention" hint="Hours to keep working files after import; 0 removes them right away." error={doc.fieldError('download-retention')}>
                <NumberInput id="download-retention" min={0} max={8760} suffix="h" value={draft.retentionHours} onChange={retentionHours => storage.set({ retentionHours })} />
              </Field>
              <Field label="Keep free" htmlFor="download-reserve" hint="Downloads pause instead of filling the disk." error={doc.fieldError('download-reserve')}>
                <NumberInput id="download-reserve" min={0} max={1024} step={0.5} suffix="GB" value={draft.reserveGB} onChange={reserveGB => storage.set({ reserveGB })} />
              </Field>
            </div>
          )}
        </Loaded>
      </SettingsSection>

      <SettingsSection title="Movies">
        <Loaded resource={movie} rows={4}>
          {draft => (
            <>
              <RootFolders id="movie-folders" error={doc.fieldError('movie-folders')} title="Folders" label="Movie folder" folders={draft.rootFolders} placeholder="/media/movies" empty="No movie folders yet." onChange={rootFolders => movie.set({ rootFolders })} />
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="Folder name" htmlFor="movie-folder-template">
                  <Input id="movie-folder-template" spellCheck={false} value={draft.folderTemplate} placeholder="{title} ({year})" className="font-mono text-[12.5px]" onChange={event => movie.set({ folderTemplate: event.target.value })} />
                </Field>
                <Field label="File name" htmlFor="movie-file-template">
                  <Input id="movie-file-template" spellCheck={false} value={draft.fileTemplate} placeholder="{title} ({year}) {quality}" className="font-mono text-[12.5px]" onChange={event => movie.set({ fileTemplate: event.target.value })} />
                </Field>
                <Field label="Import by" htmlFor="movie-import-mode" hint={importHint}>
                  <ImportModeSelect id="movie-import-mode" value={draft.importMode} onChange={importMode => movie.set({ importMode })} />
                </Field>
                <Switch id="movie-nfo" label="Write NFO files" description="Movie details beside each file for other media tools." className="sm:pt-6" checked={draft.writeNFO} onChange={writeNFO => movie.set({ writeNFO })} />
              </div>
              <NamingTokens tokens={movieTokens} />
            </>
          )}
        </Loaded>
      </SettingsSection>

      <SettingsSection title="TV">
        <Loaded resource={tv} rows={4}>
          {draft => (
            <>
              <RootFolders id="tv-folders" error={doc.fieldError('tv-folders')} title="Folders" label="TV folder" folders={draft.rootFolders} placeholder="/media/tv" empty="No TV folders yet." onChange={rootFolders => tv.set({ rootFolders })} />
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="Series folder name" htmlFor="tv-folder-template">
                  <Input id="tv-folder-template" spellCheck={false} value={draft.folderTemplate} placeholder="{title} ({year})" className="font-mono text-[12.5px]" onChange={event => tv.set({ folderTemplate: event.target.value })} />
                </Field>
                <Field label="Episode file name" htmlFor="tv-file-template" hint="Include {episodeCode} so episodes never collide.">
                  <Input id="tv-file-template" spellCheck={false} value={draft.fileTemplate} placeholder="{title} - {episodeCode}" className="font-mono text-[12.5px]" onChange={event => tv.set({ fileTemplate: event.target.value })} />
                </Field>
                <Field label="Import by" htmlFor="tv-import-mode" hint={importHint}>
                  <ImportModeSelect id="tv-import-mode" value={draft.importMode} onChange={importMode => tv.set({ importMode })} />
                </Field>
                <Switch id="tv-nfo" label="Write NFO files" description="Series and episode details beside the files." className="sm:pt-6" checked={draft.writeNFO} onChange={writeNFO => tv.set({ writeNFO })} />
              </div>
              <NamingTokens tokens={tvTokens} />
            </>
          )}
        </Loaded>
      </SettingsSection>

      <SettingsSection
        title="Music"
        aside={music.saved && !music.saved.ffprobeAvailable && <StatusDot tone="primary" className="text-muted-foreground">ffprobe not found</StatusDot>}
      >
        <Loaded resource={music} rows={4}>
          {draft => (
            <>
              <RootFolders id="music-folders" error={doc.fieldError('music-folders')} title="Folders" label="Music folder" folders={draft.rootFolders} placeholder="/media/music" empty="Add at least one music folder." onChange={rootFolders => music.set({ rootFolders })} />
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="Album folder name" htmlFor="music-folder-template">
                  <Input id="music-folder-template" spellCheck={false} value={draft.folderTemplate} placeholder="{artist}/{album} ({year})" className="font-mono text-[12.5px]" onChange={event => music.set({ folderTemplate: event.target.value })} />
                </Field>
                <Field label="Track file name" htmlFor="music-file-template">
                  <Input id="music-file-template" spellCheck={false} value={draft.fileTemplate} placeholder="{track:02} {title}" className="font-mono text-[12.5px]" onChange={event => music.set({ fileTemplate: event.target.value })} />
                </Field>
                <Field label="Import by" htmlFor="music-import-mode" hint="Torrent imports always hardlink so they keep seeding.">
                  <ImportModeSelect id="music-import-mode" value={draft.importMode} onChange={importMode => music.set({ importMode })} />
                </Field>
                <Field label="ffprobe path" htmlFor="music-ffprobe" hint="Reads tags and bitrate from imported files.">
                  <Input id="music-ffprobe" spellCheck={false} value={draft.ffprobePath} placeholder="ffprobe" className="font-mono text-[12.5px]" onChange={event => music.set({ ffprobePath: event.target.value })} />
                </Field>
              </div>
              <NamingTokens tokens={musicTokens} />
            </>
          )}
        </Loaded>
      </SettingsSection>

      <SettingsSection title="Search schedule" description="How often to look for monitored movies and episodes.">
        {movie.error || tv.error ? (
          <ErrorNote onRetry={movie.error ? movie.reload : tv.reload}>{movie.error || tv.error}</ErrorNote>
        ) : movie.draft && tv.draft ? (
          <>
            <Table className="table-fixed">
              <TableHead>
                <tr>
                  <TableHeader className="w-[18%]">Library</TableHeader>
                  <TableHeader>Check feeds</TableHeader>
                  <TableHeader>Search missing</TableHeader>
                  <TableHeader className="w-16 text-right" title="Retry failed downloads with another release">Retry</TableHeader>
                </tr>
              </TableHead>
              <tbody>
                {([['Movies', 'movie', movie.draft, movie.set], ['TV', 'tv', tv.draft, tv.set]] as const).map(([library, key, draft, set]) => (
                  <TableRow key={library} className="hover:bg-transparent">
                    <TableCell className="font-medium">{library}</TableCell>
                    <TableCell>
                      <NumberInput id={`${key}-poll`} aria-label={`${library}: check feeds every, in minutes`} aria-invalid={doc.fieldError(`${key}-poll`) ? true : undefined} min={1} max={1440} suffix="min" value={draft.pollMinutes} onChange={pollMinutes => set({ pollMinutes })} />
                    </TableCell>
                    <TableCell>
                      <NumberInput id={`${key}-search`} aria-label={`${library}: search missing every, in hours`} aria-invalid={doc.fieldError(`${key}-search`) ? true : undefined} min={1} max={8760} suffix="h" value={draft.searchHours} onChange={searchHours => set({ searchHours })} />
                    </TableCell>
                    <TableCell className="text-right">
                      <Switch label={<span className="sr-only">{library}: retry failed downloads with another release</span>} className="justify-end" checked={draft.retryFailed} onChange={retryFailed => set({ retryFailed })} />
                    </TableCell>
                  </TableRow>
                ))}
              </tbody>
            </Table>
            {scheduleError && <p role="alert" className="text-xs font-medium text-destructive">{scheduleError}</p>}
            <Field label="Start searching for movies once they are" htmlFor="movie-availability" className="sm:max-w-[calc(50%-0.5rem)]">
              <ChoiceSelect id="movie-availability" value={movie.draft.minimumAvailability} options={availability} onChange={minimumAvailability => movie.set({ minimumAvailability })} />
            </Field>
          </>
        ) : (
          <Skeleton className="h-28 w-full" />
        )}
      </SettingsSection>
    </SettingsForm>
  )
}
