/** The tags a job inherits from its host: effective minus own. */
export function hostTagsOf(job: { tags?: string[]; effective_tags?: string[] }): string[] {
  const own = new Set(job.tags ?? [])
  return (job.effective_tags ?? []).filter((tag) => !own.has(tag))
}
