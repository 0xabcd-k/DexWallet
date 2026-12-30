package com.dexwallet.app;

import android.app.Activity;
import android.content.ClipData;
import android.content.Intent;
import android.net.Uri;
import android.util.Base64;

import androidx.activity.result.ActivityResult;
import androidx.core.content.FileProvider;

import com.getcapacitor.JSObject;
import com.getcapacitor.Plugin;
import com.getcapacitor.PluginCall;
import com.getcapacitor.PluginMethod;
import com.getcapacitor.annotation.ActivityCallback;
import com.getcapacitor.annotation.CapacitorPlugin;

import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.OutputStream;
import java.util.concurrent.TimeUnit;

@CapacitorPlugin(name = "ReceiveImage")
public class ReceiveImagePlugin extends Plugin {
    private static final String PNG = "image/png";
    private static final String PREFIX = "data:image/png;base64,";
    private static final int MAX_IMAGE_CHARS = 2 * 1024 * 1024;

    private static byte[] image(PluginCall call) {
        String png = call.getString("png");
        if (png == null || !png.startsWith(PREFIX) || png.length() > MAX_IMAGE_CHARS) {
            throw new IllegalArgumentException("Invalid receive card");
        }
        return Base64.decode(png.substring(PREFIX.length()), Base64.NO_WRAP);
    }

    private File folder() {
        return new File(getContext().getCacheDir(), "receive-cards");
    }

    private File cacheImage(PluginCall call) throws IOException {
        byte[] data = image(call);
        File folder = folder();
        if (!folder.isDirectory() && !folder.mkdirs()) throw new IOException("Cannot prepare share folder");
        // Share targets may open their granted URI after the chooser returns.
        File[] previous = folder.listFiles();
        long cutoff = System.currentTimeMillis() - TimeUnit.DAYS.toMillis(1);
        if (previous != null) {
            for (File card : previous) if (card.lastModified() < cutoff) card.delete();
        }
        File file = File.createTempFile("DexWallet-", ".png", folder);
        try (FileOutputStream out = new FileOutputStream(file)) {
            out.write(data);
        }
        return file;
    }

    @PluginMethod
    public void save(PluginCall call) {
        File file;
        try {
            file = cacheImage(call);
        } catch (IOException | RuntimeException error) {
            call.reject("Cannot prepare receive card", error);
            return;
        }
        // Capacitor persists pending plugin options in the Activity state. The
        // base64 image can exceed Android's transaction limit during the picker.
        call.getData().remove("png");
        call.getData().put("card", file.getName());
        Intent create = new Intent(Intent.ACTION_CREATE_DOCUMENT)
            .addCategory(Intent.CATEGORY_OPENABLE)
            .setType(PNG)
            .putExtra(Intent.EXTRA_TITLE, "DexWallet-QR.png");
        getActivity().runOnUiThread(() -> {
            try {
                startActivityForResult(call, create, "fileSelected");
            } catch (RuntimeException error) {
                file.delete();
                call.reject("Cannot open document picker", error);
            }
        });
    }

    @ActivityCallback
    private void fileSelected(PluginCall call, ActivityResult result) {
        if (call == null) return;
        String name = call.getString("card");
        if (name == null || !name.matches("DexWallet-[0-9]+[.]png")) {
            call.reject("Missing receive card");
            return;
        }
        File card = new File(folder(), name);
        if (result.getResultCode() == Activity.RESULT_CANCELED) {
            card.delete();
            call.resolve(new JSObject().put("saved", false));
            return;
        }
        Uri uri = result.getData() == null ? null : result.getData().getData();
        if (result.getResultCode() != Activity.RESULT_OK || uri == null || !"content".equals(uri.getScheme())) {
            card.delete();
            call.reject("No output document selected");
            return;
        }
        execute(() -> {
            try (FileInputStream in = new FileInputStream(card);
                 OutputStream out = getContext().getContentResolver().openOutputStream(uri)) {
                if (out == null) throw new IOException("Cannot open receive card destination");
                byte[] buffer = new byte[8192];
                int count;
                while ((count = in.read(buffer)) != -1) out.write(buffer, 0, count);
            } catch (IOException | RuntimeException error) {
                call.reject("Cannot save receive card", error);
                return;
            } finally {
                card.delete();
            }
            call.resolve(new JSObject().put("saved", true));
        });
    }

    @PluginMethod
    public void share(PluginCall call) {
        try {
            File file = cacheImage(call);
            Uri uri = FileProvider.getUriForFile(getContext(), getContext().getPackageName() + ".fileprovider", file);
            Intent send = new Intent(Intent.ACTION_SEND)
                .setType(PNG)
                .putExtra(Intent.EXTRA_STREAM, uri)
                .putExtra(Intent.EXTRA_TEXT, call.getString("text"))
                .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
            send.setClipData(ClipData.newRawUri("DexWallet", uri));
            getActivity().runOnUiThread(() -> {
                try {
                    getActivity().startActivity(Intent.createChooser(send, null));
                    call.resolve(); // Chooser opened. Delivery is not observable.
                } catch (RuntimeException error) {
                    call.reject("Cannot open share sheet", error);
                }
            });
        } catch (IOException | RuntimeException error) {
            call.reject("Cannot prepare receive card", error);
        }
    }
}
