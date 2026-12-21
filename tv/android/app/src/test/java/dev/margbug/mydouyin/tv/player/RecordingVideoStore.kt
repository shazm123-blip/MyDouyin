package dev.margbug.mydouyin.tv.player

import android.content.ContentProvider
import android.content.ContentUris
import android.content.ContentValues
import android.net.Uri
import android.provider.MediaStore
import android.provider.MediaStore.Video.Media
import java.io.ByteArrayOutputStream
import java.util.concurrent.CopyOnWriteArrayList
import org.robolectric.Robolectric
import org.robolectric.Shadows.shadowOf

/** Capture the actual MediaStore writes, including the row used for publishing or cancelling. */
internal class RecordingVideoStore : ContentProvider() {
    val row = ContentUris.withAppendedId(Media.EXTERNAL_CONTENT_URI, 1)
    val output = ByteArrayOutputStream()
    val inserts = CopyOnWriteArrayList<ContentValues>()
    val updates = CopyOnWriteArrayList<ContentValues>()
    val deletes = CopyOnWriteArrayList<Uri>()

    override fun onCreate(): Boolean {
        shadowOf(checkNotNull(context).contentResolver).registerOutputStream(row, output)
        return true
    }

    override fun insert(uri: Uri, values: ContentValues?): Uri {
        check(uri == Media.EXTERNAL_CONTENT_URI)
        inserts.add(ContentValues(checkNotNull(values)))
        return row
    }

    override fun update(uri: Uri, values: ContentValues?, selection: String?, selectionArgs: Array<out String>?): Int {
        check(uri == row)
        updates.add(ContentValues(checkNotNull(values)))
        return 1
    }

    override fun delete(uri: Uri, selection: String?, selectionArgs: Array<out String>?): Int {
        deletes.add(uri)
        return 1
    }

    override fun getType(uri: Uri): String = "video/mp4"
    override fun query(uri: Uri, projection: Array<out String>?, selection: String?,
        selectionArgs: Array<out String>?, sortOrder: String?) = error("Unexpected query on $uri")
}

internal fun recordVideoWrites(): RecordingVideoStore =
    Robolectric.setupContentProvider(RecordingVideoStore::class.java, MediaStore.AUTHORITY)
