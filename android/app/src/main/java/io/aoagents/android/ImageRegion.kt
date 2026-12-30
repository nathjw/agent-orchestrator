package io.aoagents.android

internal const val RASTER_BYTES = 12L shl 20
// Limit source work separately from the decoded pixel budget. A long
// screenshot can exceed 16K on one axis without needing a huge bitmap.
internal const val IMAGE_SIDE = 65535
internal const val REGION_PIXELS = 2_560_000

internal data class ImageRegion(val left: Int, val top: Int, val right: Int, val bottom: Int, val sample: Int) {
    fun check(width: Int, height: Int) {
        require(left in 0 until right && right <= width && top in 0 until bottom && bottom <= height)
        require(sample in setOf(1, 2, 4, 8, 16, 32, 64))
        fun sampled(size: Int) = (size + sample - 1) / sample
        require(sampled(right - left).toLong() * sampled(bottom - top) <= REGION_PIXELS)
    }

    companion object {
        fun parse(args: Map<*, *>): ImageRegion {
            require(args.keys == setOf("source", "left", "top", "right", "bottom", "sample"))
            fun number(key: String): Int {
                val value = args[key] as Double
                require(value in 0.0..IMAGE_SIDE.toDouble() && value % 1 == 0.0)
                return value.toInt()
            }
            return ImageRegion(number("left"), number("top"), number("right"), number("bottom"), number("sample"))
        }
    }
}

internal data class RasterResult(val pages: Int, val width: Int = 0, val height: Int = 0)

// Non-PDF requests normally use page zero. This internal sentinel never comes from JS.
internal const val THUMBNAIL_PAGE = -1

internal fun overviewSample(width: Int, height: Int, thumbnail: Boolean = false): Int {
    val bound = if (thumbnail) 320 else 1600
    var sample = 1
    while (maxOf(width, height) > bound * sample) sample *= 2
    return sample
}
