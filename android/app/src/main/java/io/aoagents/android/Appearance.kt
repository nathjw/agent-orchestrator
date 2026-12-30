package io.aoagents.android

import java.util.concurrent.Executor

// The only projection of the active workspace used by the launch window.
// Never put a handle, a workspace string or arbitrary CSS in the entry document.
internal data class Appearance(val light: Boolean = false, val compact: Boolean = true) {
    private val theme get() = if (light) "light" else "dark"
    private val density get() = if (compact) "compact" else "normal"

    fun entry(html: String) = html
        .replaceFirst("data-theme=\"dark\"", "data-theme=\"$theme\"")
        .replaceFirst("data-density=\"compact\"", "data-density=\"$density\"")

    companion object {
        private const val THEME = """["",null,null,null,null,"theme"]"""
        private const val COMPACT = """["",null,null,null,null,"compact"]"""

        fun from(handle: String, workspace: String): Appearance {
            if (handle.isEmpty() || workspace.isEmpty() || workspace.length > MAX_WORKSPACE) return Appearance()
            return try {
                val view = json.fromJson(workspace) as? Map<*, *> ?: return Appearance()
                if (view["v"] != 1.0 || view["handle"] != handle) return Appearance()
                val entries = view["entries"] as? List<*> ?: return Appearance()
                var light = false
                var compact = true
                for (item in entries) {
                    val pair = item as? List<*> ?: return Appearance()
                    if (pair.size != 2) return Appearance()
                    when (pair[0]) {
                        THEME -> light = pair[1] == "light"
                        COMPACT -> compact = pair[1] != false
                    }
                }
                Appearance(light, compact)
            } catch (_: Exception) {
                Appearance()
            }
        }
    }
}

// Both callbacks run on the main thread. Release the Activity reference
// even if the local registry stays blocked after the deadline.
internal fun RegistryWorker.loadAppearance(
    main: Executor,
    schedule: (Runnable, Long) -> Unit,
    read: () -> Unit,
    launch: () -> Unit,
) {
    var pending: (() -> Unit)? = launch
    val start = Runnable {
        val action = pending
        pending = null
        action?.invoke()
    }
    schedule(start, 2_000L)
    draft {
        runCatching(read)
        main.execute(start)
    }
}
