package dev.margbug.mydouyin.tv.ui

import android.content.SharedPreferences
import dev.margbug.mydouyin.tv.core.TvSettings
import org.junit.Assert.*
import org.junit.Test

class FeedPositionTest {
    @Test fun positionFollowsIdAndExpires() {
        val anchor = FeedAnchor(123, positionDigest("book-private"), 1, 23)
        assertFalse(anchor.encode().contains("book-private"))
        assertEquals(anchor, FeedAnchor.decode(anchor.encode()))
        assertNull(FeedAnchor.decode("corrupt"))
        assertEquals(1 to 23, anchor.target(listOf("a", "book-private"), 124))
        assertEquals(0 to 0, anchor.target(listOf("book-private", "a"), 124))
        assertEquals(0 to 0, anchor.target(listOf("a"), 124))
        assertNull(anchor.target(emptyList(), 124))
        assertNull(anchor.target(listOf("a"), 122))
        assertNull(anchor.target(listOf("a"), 123 + 86_400_000L))
    }

    @Test fun feedPositionSavesRestoresAndSkipsBlankScope() {
        val prefs = InMemorySharedPreferences()
        var now = 1_000_000L
        val ids = listOf("d1", "d2", "d3", "d4")

        val writer = FeedPosition(prefs, "hongguo:recommend", ids, clockMs = { now })
        assertEquals(0, writer.index)
        assertEquals(0, writer.offset)
        writer.save(first = 2, pixels = 148)

        now += 5_000L
        val restored = FeedPosition(prefs, "hongguo:recommend", ids, clockMs = { now })
        assertEquals(2, restored.index)
        assertEquals(148, restored.offset)

        // When the item shifts in the feed, FeedPosition follows its digest with offset 0.
        val shifted = FeedPosition(prefs, "hongguo:recommend", listOf("new0", "d1", "d2", "d3", "d4"), clockMs = { now })
        assertEquals(3, shifted.index)
        assertEquals(0, shifted.offset)

        // Blank scope or null prefs never touches storage and returns (0, 0).
        val blank = FeedPosition(null, "", ids, clockMs = { now })
        blank.save(1, 50)
        assertEquals(0, blank.index)
        assertEquals(0, blank.offset)
        assertEquals(1, prefs.all.size)
    }

    @Test fun balancedBudgetAndChoices() {
        assertEquals(512, TvSettings().cacheMiB)
        assertTrue(TvSettings().adaptiveCache)
        assertFalse(TvSettings().copy(adaptiveCache = false).adaptiveCache)
        assertTrue(512 in generalCacheOptions)
        assertEquals(256, generalCacheOptions.first())
        assertEquals(8192, generalCacheOptions.last())
    }

    private class InMemorySharedPreferences : SharedPreferences {
        private val data = linkedMapOf<String, Any?>()

        override fun getAll(): MutableMap<String, *> = data.toMutableMap()
        override fun getString(key: String?, defValue: String?): String? = data[key] as? String ?: defValue
        @Suppress("UNCHECKED_CAST")
        override fun getStringSet(key: String?, defValues: MutableSet<String>?): MutableSet<String>? =
            (data[key] as? Set<String>)?.toMutableSet() ?: defValues
        override fun getInt(key: String?, defValue: Int): Int = data[key] as? Int ?: defValue
        override fun getLong(key: String?, defValue: Long): Long = data[key] as? Long ?: defValue
        override fun getFloat(key: String?, defValue: Float): Float = data[key] as? Float ?: defValue
        override fun getBoolean(key: String?, defValue: Boolean): Boolean = data[key] as? Boolean ?: defValue
        override fun contains(key: String?): Boolean = key in data
        override fun registerOnSharedPreferenceChangeListener(listener: SharedPreferences.OnSharedPreferenceChangeListener?) = Unit
        override fun unregisterOnSharedPreferenceChangeListener(listener: SharedPreferences.OnSharedPreferenceChangeListener?) = Unit

        override fun edit(): SharedPreferences.Editor = object : SharedPreferences.Editor {
            private val pending = linkedMapOf<String, Any?>()
            private val removed = mutableSetOf<String>()
            private var clearAll = false

            override fun putString(key: String?, value: String?) = apply { if (key != null) pending[key] = value }
            override fun putStringSet(key: String?, values: MutableSet<String>?) = apply { if (key != null) pending[key] = values?.toSet() }
            override fun putInt(key: String?, value: Int) = apply { if (key != null) pending[key] = value }
            override fun putLong(key: String?, value: Long) = apply { if (key != null) pending[key] = value }
            override fun putFloat(key: String?, value: Float) = apply { if (key != null) pending[key] = value }
            override fun putBoolean(key: String?, value: Boolean) = apply { if (key != null) pending[key] = value }
            override fun remove(key: String?) = apply { if (key != null) removed += key }
            override fun clear() = apply { clearAll = true }
            override fun commit(): Boolean {
                apply()
                return true
            }
            override fun apply() {
                if (clearAll) data.clear()
                removed.forEach { data.remove(it) }
                pending.forEach { (k, v) -> if (v == null) data.remove(k) else data[k] = v }
            }
        }
    }
}
