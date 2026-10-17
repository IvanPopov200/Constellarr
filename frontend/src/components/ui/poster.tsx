import { useState, type CSSProperties } from "react"
import { FilmIcon, MusicIcon, TvIcon } from "lucide-react"
import { cn } from "cn"

const kinds = {
  movie: { icon: FilmIcon, hue: "var(--hue-movies)" },
  tv: { icon: TvIcon, hue: "var(--hue-tv)" },
  music: { icon: MusicIcon, hue: "var(--hue-music)" },
}

// Artwork with a shimmer while loading and a hue-tinted fallback when missing or broken; thumbnails drop the title.
function Poster({
  src,
  title,
  kind = "movie",
  className,
  eager = false,
}: {
  src?: string | null
  title: string
  kind?: keyof typeof kinds
  className?: string
  eager?: boolean
}) {
  const [state, setState] = useState<"loading" | "loaded" | "failed">("loading")
  const [shown, setShown] = useState(src)
  if (shown !== src) {
    setShown(src)
    setState("loading")
  }
  const { icon: Icon, hue } = kinds[kind]
  const missing = !src || state === "failed"
  return (
    <div
      className={cn("@container relative isolate overflow-hidden bg-muted", className)}
      style={{ "--poster-hue": hue } as CSSProperties}
    >
      {missing ? (
        <div className="absolute inset-0 flex flex-col justify-between p-3 @max-[6rem]:items-center @max-[6rem]:justify-center @max-[6rem]:p-0 bg-[radial-gradient(120%_80%_at_20%_0%,color-mix(in_oklab,var(--poster-hue)_22%,transparent),transparent_70%),linear-gradient(to_bottom,#151822,#0c0e14)]">
          <Icon aria-hidden="true" className="size-5 text-[var(--poster-hue)] opacity-70 @max-[3rem]:size-3.5" />
          <span className="line-clamp-3 font-heading text-[13px] leading-snug font-semibold text-foreground/70 @max-[6rem]:hidden">{title}</span>
        </div>
      ) : (
        <>
          {state === "loading" && <div aria-hidden="true" className="skeleton absolute inset-0" />}
          <img
            src={src}
            alt=""
            loading={eager ? "eager" : "lazy"}
            decoding="async"
            onLoad={() => setState("loaded")}
            onError={() => setState("failed")}
            className={cn("absolute inset-0 size-full object-cover transition-opacity duration-500", state === "loaded" ? "opacity-100" : "opacity-0")}
          />
        </>
      )}
    </div>
  )
}

export { Poster }
