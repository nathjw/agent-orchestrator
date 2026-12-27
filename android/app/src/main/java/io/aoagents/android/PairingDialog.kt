package io.aoagents.android

import android.app.Activity
import android.app.AlertDialog
import android.text.InputType
import android.view.View
import android.view.WindowManager
import android.view.inputmethod.EditorInfo
import android.widget.EditText
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView

// Keep one-time bearer values out of the WebView, saved view hierarchy and autofill.
internal fun Activity.promptCode(address: String, complete: (String?) -> Unit): AlertDialog {
    val input = EditText(this).apply {
        hint = getString(R.string.pair_code)
        inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_PASSWORD
        imeOptions = EditorInfo.IME_ACTION_DONE or EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING
        isSaveEnabled = false
        importantForAutofill = View.IMPORTANT_FOR_AUTOFILL_NO_EXCLUDE_DESCENDANTS
        textDirection = View.TEXT_DIRECTION_LTR
    }
    // Keep the destination and field in the same scroller. A long address or
    // large text must not push code entry behind the keyboard.
    val inset = (20 * resources.displayMetrics.density).toInt()
    val fields = LinearLayout(this).apply {
        orientation = LinearLayout.VERTICAL
        setPadding(inset, inset / 2, inset, 0)
        addView(TextView(context).apply {
            text = getString(R.string.code_help, address)
            textSize = 16f
        })
        addView(input)
    }
    val dialog = AlertDialog.Builder(this)
        .setTitle(R.string.pair_code)
        .setView(ScrollView(this).apply { addView(fields) })
        .setPositiveButton(R.string.pair, null)
        .setNegativeButton(android.R.string.cancel) { _, _ -> complete(null) }
        .setOnCancelListener { complete(null) }
        .setOnDismissListener { input.text.clear() }
        .create()
    dialog.window?.addFlags(WindowManager.LayoutParams.FLAG_SECURE)
    @Suppress("DEPRECATION")
    dialog.window?.setSoftInputMode(
        WindowManager.LayoutParams.SOFT_INPUT_STATE_ALWAYS_VISIBLE or WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE,
    )
    dialog.show()
    fun submit() {
        val code = input.text.toString().trim()
        if (!Regex("[A-Za-z0-9]{8}").matches(code)) {
            input.error = getString(R.string.code_format)
            return
        }
        input.text.clear()
        dialog.dismiss()
        complete(code)
    }
    dialog.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener { submit() }
    input.setOnEditorActionListener { _, action, _ ->
        if (action == EditorInfo.IME_ACTION_DONE) { submit(); true } else false
    }
    input.requestFocus()
    return dialog
}
