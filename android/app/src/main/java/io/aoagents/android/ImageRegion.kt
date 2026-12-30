package io.aoagents.android

internal const val RASTER_BYTES = 12L shl 20
internal const val REGION_PIXELS = 2_560_000

internal data class ImageRegion(val left: Int, val top: Int, val right: Int, val bottom: Int, val sample: Int) {
    fun check(width: Int, height: Int) {
        require(left in 0 until right && right <= width && top in 0 until bottom && bottom <= height)
        require(sample in setOf(1, 2, 4, 8, 16))
        fun sampled(size: Int) = (size + sample - 1) / sample
        require(sampled(right - left) * sampled(bottom - top) <= REGION_PIXELS)
    }

    companion object {
        fun parse(args: Map<*, *>): ImageRegion {
            require(args.keys == setOf("source", "left", "top", "right", "bottom", "sample"))
            fun number(key: String): Int {
                val value = args[key] as Double
                require(value in 0.0..16384.0 && value % 1 == 0.0)
                return value.toInt()
            }
            return ImageRegion(number("left"), number("top"), number("right"), number("bottom"), number("sample"))
        }
    }
}

internal data class RasterResult(val pages: Int, val width: Int = 0, val height: Int = 0)

internal fun overviewSample(width: Int, height: Int): Int {
    var sample = 1
    while (maxOf(width, height) / sample > 1600) sample *= 2
    return sample
}
