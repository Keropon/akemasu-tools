// CallersOf.java - print all functions that reference given addresses (calls or data).
// Usage: analyzeHeadless ... -postScript CallersOf.java <addr1> [addr2...]
import ghidra.app.script.GhidraScript;
import ghidra.program.model.address.Address;
import ghidra.program.model.listing.*;
import ghidra.program.model.symbol.*;

public class CallersOf extends GhidraScript {
    public void run() throws Exception {
        FunctionManager fm = currentProgram.getFunctionManager();
        ReferenceManager rm = currentProgram.getReferenceManager();
        for (String arg : getScriptArgs()) {
            Address addr;
            try { addr = currentProgram.getAddressFactory().getAddress(arg); }
            catch (Exception e) { addr = currentProgram.getAddressFactory().getDefaultAddressSpace().getAddress(Long.decode(arg)); }
            String target = "UNKNOWN";
            Function tf = fm.getFunctionAt(addr);
            if (tf != null) target = tf.getName();
            println("=== refs to " + arg + " (" + target + ") ===");
            ReferenceIterator it = rm.getReferencesTo(addr);
            java.util.TreeMap<String,Integer> byFunc = new java.util.TreeMap<>();
            while (it.hasNext()) {
                Reference r = it.next();
                Address from = r.getFromAddress();
                Function cf = fm.getFunctionContaining(from);
                String key = (cf != null ? cf.getName() + " @" + cf.getEntryPoint() : "NONFUNC @" + from);
                String kind = r.getReferenceType().isCall() ? "CALL" : "ref";
                byFunc.merge(key + " [" + kind + "]", 1, Integer::sum);
            }
            for (java.util.Map.Entry<String,Integer> e : byFunc.entrySet()) {
                println("  " + e.getValue() + "x  " + e.getKey());
            }
        }
    }
}