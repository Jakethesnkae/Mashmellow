package app.mashmellow;

import android.Manifest;
import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.Intent;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.view.WindowInsets;
import android.webkit.URLUtil;
import android.webkit.ValueCallback;
import android.webkit.WebChromeClient;
import android.webkit.WebResourceRequest;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.FrameLayout;
import android.widget.TextView;
import android.widget.Toast;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;

/** A window onto the Go program, which does all the work on this phone. */
public class MainActivity extends Activity {
    private static final int PICK = 1, SAVE = 2;
    private WebView web;
    private ValueCallback<Uri[]> picking;
    private String saving, cookie;

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        FrameLayout root = new FrameLayout(this);
        root.setBackgroundColor(getColor(R.color.ground));
        root.setOnApplyWindowInsetsListener((v, in) -> {
            if (Build.VERSION.SDK_INT >= 30) {
                android.graphics.Insets i = in.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout() | WindowInsets.Type.ime());
                v.setPadding(i.left, i.top, i.right, i.bottom);
            } else {
                v.setPadding(in.getSystemWindowInsetLeft(), in.getSystemWindowInsetTop(), in.getSystemWindowInsetRight(), in.getSystemWindowInsetBottom());
            }
            return in.consumeSystemWindowInsets();
        });
        setContentView(root);
        if (Build.VERSION.SDK_INT >= 33) requestPermissions(new String[] {Manifest.permission.POST_NOTIFICATIONS}, 0);

        final String url;
        try {
            url = mobile.Mobile.start(getFilesDir().getAbsolutePath() + "/vaults", Build.MANUFACTURER + " " + Build.MODEL);
        } catch (Exception e) {
            TextView t = new TextView(this);
            t.setText("Mashmellow could not start: " + e.getMessage());
            root.addView(t);
            return;
        }
        cookie = "mashmellow=" + Uri.parse(url).getQueryParameter("key"); // for downloads, which the web view hands over
        startForegroundService(new Intent(this, EngineService.class));

        web = new WebView(this);
        web.setBackgroundColor(getColor(R.color.ground));
        WebSettings s = web.getSettings();
        s.setJavaScriptEnabled(true);
        s.setDomStorageEnabled(true);
        s.setAllowFileAccess(false);
        s.setAllowContentAccess(false);
        web.setWebViewClient(new WebViewClient() {
            @Override
            public boolean shouldOverrideUrlLoading(WebView v, WebResourceRequest r) {
                return !Uri.parse(url).getAuthority().equals(r.getUrl().getAuthority()); // nothing else opens in here
            }
        });
        web.setWebChromeClient(new WebChromeClient() {
            @Override
            public boolean onShowFileChooser(WebView v, ValueCallback<Uri[]> done, FileChooserParams p) {
                if (picking != null) picking.onReceiveValue(null);
                picking = done;
                try {
                    startActivityForResult(p.createIntent().putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true), PICK);
                } catch (ActivityNotFoundException e) {
                    picking = null;
                    return false;
                }
                return true;
            }
        });
        web.setDownloadListener((from, agent, disposition, type, size) -> {
            saving = from;
            startActivityForResult(new Intent(Intent.ACTION_CREATE_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE)
                    .setType("application/octet-stream").putExtra(Intent.EXTRA_TITLE, URLUtil.guessFileName(from, disposition, type)), SAVE);
        });
        root.addView(web);
        web.loadUrl(url);
    }

    @Override
    protected void onActivityResult(int what, int result, Intent data) {
        if (what == PICK && picking != null) {
            Uri[] out = null;
            if (result == RESULT_OK && data != null && data.getClipData() != null) {
                out = new Uri[data.getClipData().getItemCount()];
                for (int i = 0; i < out.length; i++) out[i] = data.getClipData().getItemAt(i).getUri();
            } else if (result == RESULT_OK && data != null && data.getData() != null) {
                out = new Uri[] {data.getData()};
            }
            picking.onReceiveValue(out);
            picking = null;
        }
        if (what == SAVE && result == RESULT_OK && data != null && saving != null) {
            String from = saving;
            Uri to = data.getData();
            new Thread(() -> save(from, to)).start();
        }
    }

    private void save(String from, Uri to) {
        String said = "Saved.";
        try {
            HttpURLConnection c = (HttpURLConnection) new URL(from).openConnection();
            c.setRequestProperty("Cookie", cookie);
            try (InputStream in = c.getInputStream(); OutputStream out = getContentResolver().openOutputStream(to)) {
                byte[] b = new byte[65536];
                for (int n; (n = in.read(b)) > 0; ) out.write(b, 0, n);
            }
        } catch (Exception e) {
            said = "The download failed: " + e.getMessage();
        }
        String text = said;
        runOnUiThread(() -> Toast.makeText(this, text, Toast.LENGTH_LONG).show());
    }

    @Override
    public void onBackPressed() {
        moveTaskToBack(true); // terminals keep running
    }
}
