import { useState, type CSSProperties } from "react"
import { FilmIcon, MusicIcon, TvIcon } from "lucide-react"
import { cn } from "cn"

const kinds = {
  movie: { icon: FilmIcon, hue: "var(--hue-movies)" },
  tv: { icon: TvIcon, hue: "var(--hue-tv)" },
  music: { icon: MusicIcon, hue: "var(--hue-music)" },
}

// Local artwork at double the rendered width, which the server snaps to a cached 96/192/384 px thumbnail.
function thumbnailSrc(src: string | null | undefined, width?: number) {
  return src && width && src.startsWith("/api/") ? `${src}${src.includes("?") ? "&" : "?"}w=${Math.ceil(width * 2)}` : src
}

// Artwork with a shimmer while loading and a typeset title card when missing or broken; thumbnails drop the title.
function Poster({
  src,
  title,
  kind = "movie",
  className,
  eager = false,
  width,
}: {
  src?: string | null
  title: string
  kind?: keyof typeof kinds
  className?: string
  eager?: boolean
  // Rendered width in CSS pixels; local artwork is then requested at a matching thumbnail size.
  width?: number
}) {
  const url = thumbnailSrc(src, width)
  const [state, setState] = useState<"loading" | "loaded" | "failed">("loading")
  const [shown, setShown] = useState(url)
  if (shown !== url) {
    setShown(url)
    setState("loading")
  }
  const { icon: Icon, hue } = kinds[kind]
  const missing = !url || state === "failed"
  return (
    <div
      className={cn("@container relative isolate overflow-hidden bg-muted", className)}
      style={{ "--poster-hue": hue } as CSSProperties}
    >
      {missing ? (
        <div className="absolute inset-0 flex flex-col justify-between bg-raised p-[9%] @max-[6rem]:items-center @max-[6rem]:justify-center @max-[6rem]:p-0">
          <Icon aria-hidden="true" className="size-4 text-[var(--poster-hue)] opacity-70 @max-[3rem]:size-3.5" />
          <span className="line-clamp-4 text-[clamp(12px,11cqw,20px)] leading-[1.15] font-semibold tracking-[-0.015em] text-foreground/80 @max-[6rem]:hidden">{title}</span>
        </div>
      ) : (
        <>
          {state === "loading" && <div aria-hidden="true" className="skeleton absolute inset-0" />}
          <img
            src={url}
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

export { Poster, thumbnailSrc }
