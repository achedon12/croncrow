import { forwardRef } from 'react'
import type { LucideIcon, LucideProps } from 'lucide-react'

/** GitLab's tanuki, sized and colored like the icons next to it (lucide has no brand icons). */
export const GitLabMark = forwardRef<SVGSVGElement, LucideProps>(function GitLabMark({ size = 24, color = 'currentColor', className, ...props }, ref) {
  return (
    <svg ref={ref} xmlns="http://www.w3.org/2000/svg" width={size} height={size} viewBox="0 0 24 24" fill={color} className={className} {...props}>
      <path d="m23.6 9.593-.033-.086L20.3.98a.851.851 0 0 0-.336-.405.874.874 0 0 0-1 .054.875.875 0 0 0-.29.44L16.47 7.818H7.537L5.333 1.07a.857.857 0 0 0-.29-.441.874.874 0 0 0-1-.054.859.859 0 0 0-.336.405L.433 9.502l-.032.086a6.066 6.066 0 0 0 2.012 7.01l.01.009.03.021 4.977 3.727 2.462 1.863 1.5 1.132a1.008 1.008 0 0 0 1.22 0l1.499-1.132 2.461-1.863 5.006-3.75.013-.01a6.068 6.068 0 0 0 2.009-7.002Z" />
    </svg>
  )
}) as unknown as LucideIcon
