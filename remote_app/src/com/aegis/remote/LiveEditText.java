package com.aegis.remote;

import android.content.Context;
import android.util.AttributeSet;
import android.view.KeyEvent;
import android.view.inputmethod.EditorInfo;
import android.view.inputmethod.InputConnection;
import android.view.inputmethod.InputConnectionWrapper;
import android.widget.EditText;

/** EditText que intercepta Retroceso/Backspace incluso cuando el campo esta vacio en teclados IME. */
public class LiveEditText extends EditText {

    public interface OnEmptyBackspaceListener {
        void onEmptyBackspace();
    }

    private OnEmptyBackspaceListener backspaceListener;

    public LiveEditText(Context context) {
        super(context);
    }

    public LiveEditText(Context context, AttributeSet attrs) {
        super(context, attrs);
    }

    public LiveEditText(Context context, AttributeSet attrs, int defStyleAttr) {
        super(context, attrs, defStyleAttr);
    }

    public void setOnEmptyBackspaceListener(OnEmptyBackspaceListener listener) {
        this.backspaceListener = listener;
    }

    @Override
    public InputConnection onCreateInputConnection(EditorInfo outAttrs) {
        InputConnection ic = super.onCreateInputConnection(outAttrs);
        if (ic == null) return null;
        return new LiveInputConnection(ic);
    }

    private final class LiveInputConnection extends InputConnectionWrapper {
        LiveInputConnection(InputConnection target) {
            super(target, true);
        }

        @Override
        public boolean deleteSurroundingText(int beforeLength, int afterLength) {
            if (beforeLength > 0 && afterLength == 0 && length() == 0) {
                if (backspaceListener != null) {
                    backspaceListener.onEmptyBackspace();
                }
                return true;
            }
            return super.deleteSurroundingText(beforeLength, afterLength);
        }

        @Override
        public boolean sendKeyEvent(KeyEvent event) {
            if (event.getAction() == KeyEvent.ACTION_DOWN
                    && event.getKeyCode() == KeyEvent.KEYCODE_DEL
                    && length() == 0) {
                if (backspaceListener != null) {
                    backspaceListener.onEmptyBackspace();
                }
                return true;
            }
            return super.sendKeyEvent(event);
        }
    }
}
